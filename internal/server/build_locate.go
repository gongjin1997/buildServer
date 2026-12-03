package server

import (
	"context"
	"strings"
	"sync"

	buildengine "swr.local/swr-builder/internal/build"
	"swr.local/swr-builder/internal/store"
)

// locateERPPushTarget finds the organization that holds the app's image. A registry can grant a project several
// organizations, and an app's image may live in one that is not the environment's default (on the site, fin, hr and
// enc-dec sit in metaerp-beta15 while the default is metaerp_sdk). When the default organization has no tag of the
// app's repository, the other organizations granted on the same connection are read; the one with the newest version
// wins. With no image anywhere the default stays (the first build creates the repository there).
//
// It returns the chosen push option (nil when the environment has no default to start from) and what was searched.
func (s *Server) locateERPPushTarget(q *Request, app store.Row, envID int64) (store.Row, store.Row, error) {
	env, err := s.erpBuildEnvironment(q, app, envID)
	if err != nil {
		return nil, nil, err
	}
	options, err := s.erpPushOptions(q.Context(), s.DB.SQL, app, env)
	if err != nil {
		return nil, nil, err
	}
	def, err := selectERPPushTarget(options, store.Row{})
	if err != nil {
		return nil, nil, nil // No default: the page keeps asking the user to choose.
	}
	conn, err := s.buildReadConnection(q.Context(), def)
	if err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithTimeout(q.Context(), max(buildCatalogTimeout, 2*conn.settings.Registry.RequestTimeout()))
	defer cancel()
	ctx = buildengine.WithRegistryLog(ctx, "registry_id", def["id"], "registry_version", def["version"], "credential_purpose", "version_read", "build_role", "locate_organization")
	registry := s.registryClient(conn.settings)
	data := appDataForTier(store.Object(app["data"]), store.String(env["tier"]))
	probe := func(org string) store.Row {
		tags, err := buildengine.RepositoryTags(ctx, registry, data, org)
		switch {
		case err != nil:
			return store.Row{"organization": org, "status": "unreadable", "message": impactError(err)}
		case len(tags) == 0:
			return store.Row{"organization": org, "status": "empty"}
		}
		return store.Row{"organization": org, "status": "found", "latest": tags[0]}
	}
	defaultOrg := store.String(def["organization"])
	info := store.Row{"default_organization": defaultOrg, "organization_source": "default"}
	first := probe(defaultOrg)
	searched := []store.Row{first}
	info["searched_organizations"] = searched
	// The default has the image, or cannot be read (its error shows on the page as before): nothing to search.
	if first["status"] != "empty" {
		return def, info, nil
	}
	var others []store.Row
	for _, option := range options {
		if store.Int(option["id"]) == store.Int(def["id"]) && store.String(option["organization"]) != defaultOrg {
			others = append(others, option)
		}
	}
	results := make([]store.Row, len(others))
	var wg sync.WaitGroup
	slots := make(chan struct{}, 4)
	for i, option := range others {
		wg.Add(1)
		go func() {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			results[i] = probe(store.String(option["organization"]))
		}()
	}
	wg.Wait()
	var chosen store.Row
	for i, result := range results {
		searched = append(searched, result)
		if result["status"] != "found" {
			continue
		}
		if chosen == nil || buildengine.VersionLess(store.String(chosen["latest"]), store.String(result["latest"])) {
			chosen = store.Clone(others[i])
			chosen["latest"] = result["latest"]
		}
	}
	info["searched_organizations"] = searched
	if chosen == nil {
		info["organization_source"] = "fallback"
		return def, info, nil
	}
	info["organization_source"] = "located"
	delete(chosen, "latest")
	return chosen, info, nil
}

// locateRequested reports whether the version catalog should look for the organization that holds the image:
// only when asked and when the page has not chosen a registry or organization itself.
func locateRequested(q *Request, selection store.Row) bool {
	return q.R.URL.Query().Get("locate") == "1" && store.Int(selection["registry_id"]) == 0 && strings.TrimSpace(store.String(selection["organization"])) == ""
}
