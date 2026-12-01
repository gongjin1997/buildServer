package server

import (
	"context"
	"database/sql"
	"regexp"
	"slices"
	"strings"
	buildengine "swr.local/swr-builder/internal/build"

	"swr.local/swr-builder/internal/store"
)

var registryOrganization = regexp.MustCompile("^[a-z0-9]+([._-][a-z0-9]+)*$")

func (s *Server) publicCluster(row store.Row) store.Row {
	out := store.Clone(row)
	delete(out, "credential_encrypted")
	out["tiers"] = store.Strings(row["tiers"])
	encrypted := store.String(row["credential_encrypted"])
	if row["provider"] == clusterCCE {
		out["cce_credentials_set"] = encrypted != ""
	}
	if encrypted == "" {
		out[clusterSkipTLSVerify] = false
	} else if credential, cce, err := s.openClusterCredential(encrypted); err == nil {
		out[clusterSkipTLSVerify] = cce.SkipTLSVerify || store.Bool(credential[clusterSkipTLSVerify])
		if row["provider"] == clusterCCE {
			// An automatic renewal shows its own expiry instead of the stored certificate's.
			if exp, ok := s.cceCertificates.expiresAt(cce.targetDigest(store.String(row["server"]))); ok && exp.After(cce.Certificate.ExpiresAt) {
				out["credential_expires_at"] = exp.UTC().Format("2006-01-02T15:04:05Z")
				out["credential_renewed"] = true
			}
			if cce.Region != "" {
				out["cce_region"] = cce.Region
			}
			if cce.DomainID != "" {
				out["cce_domain_id"] = cce.DomainID
			}
			if cce.AuthAlgorithm != "" {
				out["cce_auth_algorithm"] = cce.AuthAlgorithm
			}
		}
	}
	return out
}

func (s *Server) connectionRoutes() {
	s.cceRoutes()
	for _, path := range []string{"/api/registries/test-draft", "/api/registries/{id}/test-draft"} {
		s.Handle("POST", path, "settings.manage", false, false, s.probeRegistryDraft)
	}
	for _, kind := range []string{"registries", "clusters"} {
		isRegistry := kind == "registries"
		permission, object := "cluster.manage", "cluster"
		if isRegistry {
			permission, object = "settings.manage", "registry"
		}
		path := "/api/" + kind
		query := "SELECT * FROM clusters WHERE deleted_at IS NULL"
		if isRegistry {
			query = registrySelect + " AND r.scope_type='platform'"
		}
		order := " ORDER BY CASE preset_key WHEN 'dev' THEN 1 WHEN 'test' THEN 2 WHEN 'prod' THEN 3 ELSE 4 END, name,id"
		public := func(ctx context.Context, row store.Row) (store.Row, error) {
			if isRegistry {
				return s.registryPublic(ctx, row)
			}
			return s.publicCluster(row), nil
		}
		byID := " AND id=$1"
		if isRegistry {
			byID = " AND r.id=$1"
		}
		s.Handle("GET", path, permission, false, false, func(q *Request) (any, error) {
			rows, err := s.DB.Query(q.Context(), query+order)
			if err != nil {
				return nil, err
			}
			out := []store.Row{}
			for _, r := range rows {
				if t := q.R.URL.Query().Get("tier"); t != "" && !usableInTier(r["tiers"], t) {
					continue
				}
				if filter := q.R.URL.Query().Get("status"); filter != "" && r["status"] != filter {
					continue
				}
				row, err := public(q.Context(), r)
				if err != nil {
					return nil, err
				}
				row["can_manage"] = q.User.In(object, store.Int(row["id"]), permission)
				if matchSearch(q, row, "name", "server", "organization", "cce_cluster_name", "cce_cluster_id") {
					out = append(out, row)
				}
			}
			return page(q, out), nil
		})
		s.Handle("GET", path+"/{id}", permission, false, false, func(q *Request) (any, error) {
			r, err := s.DB.One(q.Context(), query+byID, q.ID())
			if err != nil {
				return nil, err
			}
			row, err := public(q.Context(), r)
			if err == nil {
				row["can_manage"] = q.User.In(object, q.ID(), permission)
			}
			return row, err
		})
		for _, method := range []string{"POST", "PUT"} {
			end := path
			if method == "PUT" {
				end += "/{id}"
			}
			s.Handle(method, end, permission, false, false, func(q *Request) (any, error) {
				m, e := q.Body()
				if e != nil {
					return nil, e
				}
				id := q.ID()
				requestedTier := ""
				if (id == 0 && m["tiers"] == nil) || slices.Contains(store.Strings(m["tiers"]), "prod") {
					requestedTier = "prod"
				}
				if !q.User.InTier(object, id, permission, requestedTier) {
					return nil, forbidden()
				}
				var clusterWrite store.Row
				var observedVersion int64
				if !isRegistry {
					var old store.Row
					if id > 0 {
						old, e = s.get(q.Context(), "clusters", id)
						if e != nil {
							return nil, e
						}
						observedVersion = store.Int(old["version"])
						if base, ok := m["base_version"]; ok && store.Int(base) != observedVersion {
							return nil, conflict("集群已更新，请刷新后重试")
						}
					}
					clusterWrite, e = s.clusterWriteFields(q.Context(), m, old)
					if e != nil {
						return nil, e
					}
				}
				var before store.Row
				e = s.DB.Tx(q.Context(), func(tx *sql.Tx) error {
					if id > 0 {
						lock := " FOR UPDATE"
						if isRegistry {
							lock = " FOR UPDATE OF r"
						}
						r, err := store.One(q.Context(), tx, query+byID+lock, id)
						if err != nil {
							return err
						}
						if !isRegistry && store.Int(r["version"]) != observedVersion {
							return conflict("集群已更新，请刷新后重试")
						}
						before, err = public(store.ReadTransaction(q.Context(), tx), r)
						if err != nil {
							return err
						}
					}
					if isRegistry {
						id, e = s.saveRegistry(q.Context(), tx, id, m, "", q.User.ID())
						return e
					}
					if id == 0 {
						id, e = store.Insert(q.Context(), tx, "clusters", clusterWrite)
						return e
					}
					if err := store.Update(q.Context(), tx, "clusters", id, clusterWrite); err != nil {
						return err
					}
					latest, err := store.One(q.Context(), tx, "SELECT server,credential_encrypted,updated_at,version FROM clusters WHERE id=$1", id)
					if err != nil {
						return err
					}
					_, err = tx.ExecContext(q.Context(), "UPDATE environment_cluster_connections SET server=$1,credential=$2,pinned_at=$3,version=$4 WHERE cluster_id=$5",
						latest["server"], latest["credential_encrypted"], latest["updated_at"], latest["version"], id)
					return err
				})
				if e != nil {
					return nil, e
				}

				r, e := s.DB.One(q.Context(), query+byID, id)
				if e != nil {
					return nil, e
				}
				if isRegistry && r["preset_key"] == "legacy" {
					_ = s.LoadSettings(q.Context())
				}
				result, err := public(q.Context(), r)
				if err != nil {
					return nil, err
				}
				changed := []string{}
				for _, key := range []string{"name", "tiers", "enabled", "server", "organization", "ak", "sk", "project", "pull_ak", "pull_sk", "pull_project", "timeout", "username", "password", "pull_username", "pull_password", "insecure", clusterSkipTLSVerify, "ca_pem", "auth_server", "kubeconfig", "provider", "access_mode", "cce_endpoint", "cce_region", "cce_project_id", "cce_domain_id", "cce_auth_algorithm", "cce_cluster_id", "cce_ak", "cce_sk", "cce_endpoint_ca", "cert_duration_days"} {
					value, provided := m[key]
					if !provided {
						continue
					}
					secret := slices.Contains([]string{"ak", "sk", "pull_ak", "pull_sk", "password", "pull_password", "kubeconfig", "cce_ak", "cce_sk", "cce_endpoint_ca", "ca_pem"}, key)
					clearedCA := (key == "cce_endpoint_ca" || key == "ca_pem") && store.Bool(before[key+"_set"])
					if secret && (store.String(value) != "" || clearedCA) || !secret && store.Digest(before[key]) != store.Digest(result[key]) {
						changed = append(changed, key)
					}
				}
				q.AuditContext(object+".save", id, store.Row{"object_name": r["name"], "scope_type": "global", "version": r["version"], "changed_fields": changed})
				return result, nil
			})
		}
		s.Handle("GET", path+"/{id}/usage", permission, false, false, func(q *Request) (any, error) {
			if _, err := s.DB.One(q.Context(), query+byID, q.ID()); err != nil {
				return nil, err
			}
			return s.connectionUsage(q, s.DB.SQL, object)
		})
		s.Handle("DELETE", path+"/{id}", permission, false, false, func(q *Request) (any, error) {
			return s.deleteBusinessObject(q, object, q.ID())
		})
		s.Handle("POST", path+"/{id}/test", permission, false, false, func(q *Request) (any, error) {
			if !q.User.In(object, q.ID(), permission) {
				return nil, forbidden()
			}
			row, err := s.DB.One(q.Context(), query+byID, q.ID())
			if err != nil {
				return nil, err
			}
			if row["status"] == "draft" {
				return nil, invalid("请先填写连接配置")
			}
			if !isRegistry && row["provider"] == clusterCCE {
				return s.testCCE(q, row)
			}
			table, where := "clusters", "id=$3 AND version=$4 AND deleted_at IS NULL"
			state, msg := "connected", "连接成功"
			var registryResult any
			if isRegistry {
				c, loadErr := s.connectionAt(q.Context(), q.ID(), row["version"], registryPush)
				if loadErr != nil {
					return nil, loadErr
				}
				credentialPurpose := "推送"
				if c.Registry.Username == "" || c.Registry.Password == "" {
					c, loadErr = s.connectionAt(q.Context(), q.ID(), row["version"], registryPull)
					if loadErr != nil {
						return nil, loadErr
					}
					credentialPurpose = "拉取"
				}
				probeContext := buildengine.WithRegistryLog(q.Context(), "registry_id", q.ID(), "registry_version", row["version"])
				probe, probeErr := probeRegistry(probeContext, c, credentialPurpose)
				state, msg, err = probe.Status, probe.Message, probeErr
				registryResult = probe
				table, where = "registry_connections", "resource_id=$3 AND EXISTS(SELECT 1 FROM resources r JOIN resource_versions v ON r.current_version_id=v.id WHERE r.id=$3 AND v.number=$4 AND r.deleted_at IS NULL)"
			} else {
				client, e := s.kubeForClusterCredential(q.Context(), store.String(row["server"]), store.String(row["credential_encrypted"]), false)
				if e != nil {
					return nil, e
				}
				_, err = client.Do(q.Context(), "GET", "/version", nil)
				if err != nil {
					state, msg = "error", "连接失败，请检查地址、网络和凭据"
				}
			}
			result, e := s.DB.Exec(q.Context(), "UPDATE "+table+" SET status=$1,last_test_message=$2,last_test_at=CURRENT_TIMESTAMP WHERE "+where, state, msg, q.ID(), row["version"])
			if e != nil {
				return nil, e
			}
			if n, _ := result.RowsAffected(); n == 0 {
				return nil, conflict("配置在测试期间已更新，请重试")
			}
			if err != nil {
				q.AuditContext(object+".test_failed", q.ID(), store.Row{"object_name": row["name"], "result": "failed", "scope_type": "global", "version": row["version"]})
				if isRegistry {
					return nil, err
				}
				return nil, fail(502, "CONNECTION_UNAVAILABLE", msg)
			}
			q.AuditContext(object+".test", q.ID(), store.Row{"object_name": row["name"], "scope_type": "global", "version": row["version"]})
			if isRegistry {
				return registryResult, nil
			}
			return store.Row{"ok": true, "status": state, "message": msg}, nil
		})
	}
}

func (s *Server) clusterWriteFields(ctx context.Context, m, old store.Row) (store.Row, error) {
	name := strings.TrimSpace(store.String(m["name"]))
	if name == "" {
		name = store.String(old["name"])
	}
	if name == "" || len([]rune(name)) > 120 {
		return nil, invalid("请填写有效集群名称")
	}
	labels, err := tierLabels(m["tiers"], old["tiers"])
	if err != nil {
		return nil, err
	}
	fields := store.Row{"name": name, "tiers": store.JSON(labels), "updated_at": now(), "version": store.Int(old["version"]) + 1}
	if v, ok := m["enabled"]; ok {
		enabled, ok := v.(bool)
		if !ok {
			return nil, invalid("启用状态无效")
		}
		fields["enabled"] = enabled
	}
	cluster, err := s.clusterConfiguration(ctx, m, old)
	if err != nil {
		return nil, err
	}
	for key, value := range cluster {
		fields[key] = value
	}
	if old == nil {
		if fields["status"] == nil {
			fields["status"] = "draft"
		}
		fields["created_at"] = now()
	}
	return fields, nil
}
func (s *Server) connectionUsage(q *Request, db store.Queryer, kind string) (store.Row, error) {
	id := q.ID()
	items := []store.Row{}
	add := func(typ, sql string) error {
		rows, err := store.Query(q.Context(), db, sql, id)
		for _, r := range rows {
			r["type"] = typ
			items = append(items, r)
		}
		return err
	}
	if kind == "cluster" {
		if err := add("namespace", "SELECT id,name FROM namespaces WHERE cluster_id=$1 AND deleted_at IS NULL"); err != nil {
			return nil, err
		}
		if err := add("environment", "SELECT DISTINCT e.id,e.name FROM environments e JOIN environment_selections s ON e.id=s.environment_id WHERE s.target_type='cluster' AND s.target_id=$1 AND e.deleted_at IS NULL"); err != nil {
			return nil, err
		}
		if err := add("deployment", "SELECT d.id,d.target_name AS name FROM deployment_cluster_snapshots p JOIN deployments d ON d.id=p.deployment_id WHERE p.cluster_id=$1 AND d.status IN "+activeDeployments); err != nil {
			return nil, err
		}
	} else {
		if err := add("project", "SELECT DISTINCT p.id,p.name FROM project_registry_orgs g JOIN projects p ON p.id=g.project_id WHERE g.registry_id=$1 AND p.deleted_at IS NULL"); err != nil {
			return nil, err
		}
		if err := add("environment", "SELECT DISTINCT e.id,e.name FROM environment_selections s JOIN environments e ON e.id=s.environment_id WHERE s.target_type='swr' AND s.target_id=$1 AND e.deleted_at IS NULL"); err != nil {
			return nil, err
		}
		if err := add("environment", "SELECT id,name FROM environments WHERE erp_base_registry_id=$1 AND deleted_at IS NULL"); err != nil {
			return nil, err
		}
		if err := add("build", "SELECT id,image AS name FROM jobs WHERE (registry_id=$1 OR base_registry_id=$1) AND status IN "+activeBuilds); err != nil {
			return nil, err
		}
		if err := add("deployment", "SELECT id,image AS name FROM deployments WHERE (registry_id=$1 OR source_registry_id=$1) AND status IN "+activeDeployments); err != nil {
			return nil, err
		}
		u, err := s.resourceUsage(q, db, id)
		if err != nil {
			return nil, err
		}
		for _, raw := range store.Array(u["items"]) {
			r := store.Object(raw)
			if !slices.ContainsFunc(items, func(x store.Row) bool {
				return x["type"] == r["type"] && store.String(x["id"]) == store.String(r["id"])
			}) {
				items = append(items, r)
			}
		}
		if n := store.Int(u["total"]); n > 0 && len(items) == 0 {
			items = append(items, store.Row{"type": "resource", "name": "资源或服务绑定", "id": id})
		}
	}
	return store.Row{"total": len(items), "items": items}, nil
}
