package server

import "swr.local/swr-builder/internal/store"

func (s *Server) productTree(q *Request) (any, error) {
	projects, e := s.DB.Query(q.Context(), "SELECT id,name,slug FROM projects WHERE deleted_at IS NULL ORDER BY name,id")
	if e != nil {
		return nil, e
	}
	apps, e := s.DB.Query(q.Context(), "SELECT id,project_id,name,data FROM apps WHERE deleted_at IS NULL ORDER BY name,id")
	if e != nil {
		return nil, e
	}
	byProject := map[int64][]store.Row{}
	for _, a := range apps {
		if q.User.Can("platform.admin") {
			a["repository"] = store.Object(a["data"])["repository"]
		}
		if name := appDisplayName(store.Object(a["data"])); name != "" {
			a["display_name"] = name
		}
		delete(a, "data")
		pid := store.Int(a["project_id"])
		if q.User.In("project", pid, "app.view") {
			byProject[pid] = append(byProject[pid], a)
		}
	}
	out := []store.Row{}
	for _, p := range projects {
		pid := store.Int(p["id"])
		children := byProject[pid]
		if !q.User.In("project", pid, "project.view") && len(children) == 0 {
			continue
		}
		if children == nil {
			children = []store.Row{}
		}
		p["apps"] = children
		out = append(out, p)
	}
	return store.Row{"items": out}, nil
}
