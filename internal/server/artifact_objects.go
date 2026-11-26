package server

import (
	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

// A preview hashes stable inputs; the durable deployment seals the entire private
// recipe, including any ordinary settings used in a credential expression.
func (s *Server) sealArtifactObjects(objects []store.Row) ([]store.Row, error) {
	out := make([]store.Row, len(objects))
	copy(out, objects)
	for i, obj := range objects {
		if obj["kind"] != "Secret" {
			continue
		}
		entries := store.Object(obj["x-swr-secret-entries"])
		copied := false
		sealed := map[string]string{}
		for key, raw := range entries {
			entry := store.Object(raw)
			recipe := store.Object(entry["artifact_recipe"])
			if len(recipe) == 0 || recipe["sealed"] != nil {
				continue
			}
			if !copied {
				out[i] = store.Clone(obj)
				copied = true
			}
			hash := store.Digest(recipe)
			cipher, ok := sealed[hash]
			if !ok {
				var err error
				cipher, err = s.Box.Encrypt(store.JSON(recipe))
				if err != nil {
					return nil, err
				}
				sealed[hash] = cipher
			}
			target := store.Object(store.Object(out[i]["x-swr-secret-entries"])[key])
			target["artifact_recipe"] = store.Row{"sealed": cipher}
		}
	}
	return out, nil
}

// Package secrets are mounted as files. Drop the empty generic envFrom Secret when
// no other container field, projection or mount refers to it.
func omitEmptyArtifactEnvSecret(objects []store.Row, name string) []store.Row {
	var workload, empty store.Row
	for _, o := range objects {
		if delivery.IsWorkload(o["kind"]) {
			workload = o
		}
		if o["kind"] == "Secret" && store.String(store.Object(o["metadata"])["name"]) == name && len(store.Object(o["x-swr-secret-entries"])) == 0 && len(store.Object(o["data"])) == 0 {
			empty = o
		}
	}
	if workload == nil || empty == nil {
		return objects
	}
	pod := podSpec(workload)
	containers := store.Array(pod["containers"])
	if len(containers) == 0 {
		return objects
	}
	c := store.Object(containers[0])
	before := c["envFrom"]
	remaining := []any{}
	for _, v := range store.Array(before) {
		if store.String(store.Object(store.Object(v)["secretRef"])["name"]) != name {
			remaining = append(remaining, v)
		}
	}
	c["envFrom"] = remaining
	if podReferences(pod)["Secret/"+name] {
		c["envFrom"] = before
		return objects
	}
	out := make([]store.Row, 0, len(objects)-1)
	for _, o := range objects {
		if objectKey(o) != "Secret/"+name {
			out = append(out, o)
		}
	}
	return out
}
