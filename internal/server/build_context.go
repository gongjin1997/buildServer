package server

import (
	"context"
	"fmt"
	"strings"
	"time"

	buildengine "swr.local/swr-builder/internal/build"
	"swr.local/swr-builder/internal/store"
)

// 一次构建读取先固定连接，再读取版本和清单；标签、预览与入队校验共用选择规则。
type buildReadConnection struct {
	reference store.Row
	settings  liveSettings
}

func (s *Server) buildReadConnection(ctx context.Context, reference store.Row) (buildReadConnection, error) {
	cfg, err := s.connectionAt(ctx, reference["id"], reference["version"], registryBuildRead)
	if err == nil && store.Int(reference["current_version"]) > store.Int(reference["version"]) && reference["current_endpoint"] == nil {
		current, currentErr := s.connectionAt(ctx, reference["id"], reference["current_version"], registryBuildRead)
		if currentErr == nil {
			reference = store.Clone(reference)
			reference["current_endpoint"], _ = buildengine.RegistryEndpoint(current.Registry)
		}
	}
	return buildReadConnection{reference: reference, settings: cfg}, err
}

func (c buildReadConnection) context(ctx context.Context, role string) context.Context {
	return buildengine.WithRegistryLog(ctx, "registry_id", c.reference["id"], "registry_version", c.reference["version"],
		"credential_purpose", "build_read", "build_role", role, "connection_selection", c.reference["selection"])
}

func (c buildReadConnection) source(role string) string {
	if name := strings.TrimSpace(store.String(c.reference["name"])); name != "" {
		return fmt.Sprintf("%s（%s）", role, name)
	}
	return role
}

func (c buildReadConnection) public() store.Row {
	endpoint, _ := buildengine.RegistryEndpoint(c.settings.Registry)
	result := store.Row{"id": c.reference["id"], "name": c.reference["name"], "version": c.reference["version"],
		"endpoint": endpoint, "selection": c.reference["selection"]}
	for _, key := range []string{"current_version", "current_endpoint"} {
		if c.reference[key] != nil {
			result[key] = c.reference[key]
		}
	}
	return result
}

type erpBuildScope struct {
	environment, push store.Row
	target, root      buildReadConnection
	rootErr           error
}

func (scope erpBuildScope) timeout() time.Duration {
	read := scope.target.settings.Registry.RequestTimeout()
	if scope.rootErr == nil {
		read = max(read, scope.root.settings.Registry.RequestTimeout())
	}
	return max(buildPreviewTimeout, 3*read)
}

func (s *Server) erpBuildScope(q *Request, app, selection store.Row) (erpBuildScope, error) {
	ctx := q.Context()
	env, err := s.erpBuildEnvironment(q, app, store.Int(selection["environment_id"]))
	if err != nil {
		return erpBuildScope{}, err
	}
	options, err := s.erpPushOptions(ctx, s.DB.SQL, app, env)
	if err != nil {
		return erpBuildScope{}, err
	}
	push, err := selectERPPushTarget(options, selection)
	if err != nil {
		return erpBuildScope{}, err
	}
	target, err := s.buildReadConnection(ctx, push)
	if err != nil {
		return erpBuildScope{}, err
	}
	scope := erpBuildScope{environment: env, push: push, target: target}
	root, err := s.erpBuildRootConnection(ctx, s.DB.SQL, env, push)
	if err == nil {
		scope.root, err = s.buildReadConnection(ctx, root)
	}
	scope.rootErr = err
	return scope, nil
}

// 同一个资源身份只用本次目标连接的一个快照。独立基础仓库仍使用环境指定的连接。
func (s *Server) erpBuildRootConnection(ctx context.Context, db store.Queryer, env, target store.Row) (store.Row, error) {
	host, _, _, err := buildengine.ERPImageReference(store.String(env["erp_base_image"]))
	if err != nil {
		return nil, invalid(err.Error())
	}
	explicit := store.Int(env["erp_base_registry_id"])
	sameIdentity := explicit == store.Int(target["id"])
	if explicit == 0 {
		bound, boundErr := erpEnvironmentRegistry(ctx, db, env["id"])
		if boundErr == nil {
			boundID := store.Int(bound["target_id"])
			sameIdentity = boundID == 0 || boundID == store.Int(target["id"])
		}
	}
	if sameIdentity && strings.EqualFold(registryHost(store.String(target["server"])), host) {
		root := store.Clone(target)
		root["selection"] = "build_target"
		return root, nil
	}
	root, err := s.erpRootConnection(ctx, db, env, host)
	if err != nil {
		return nil, err
	}
	root = store.Clone(root)
	root["selection"] = "environment"
	return root, nil
}

func (s *Server) describeERPBuildSource(ctx context.Context, env, target store.Row) {
	root, err := s.erpBuildRootConnection(ctx, s.DB.SQL, env, target)
	if err == nil {
		var connection buildReadConnection
		connection, err = s.buildReadConnection(ctx, root)
		if err == nil {
			target["root_connection"] = connection.public()
		}
	}
	if err != nil {
		target["root_error"] = impactError(err)
	}
}
