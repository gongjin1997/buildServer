package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"unicode/utf8"

	"swr.local/swr-builder/internal/contracts"
	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

// Only the environment editor owns local declarations. A preset can require the same
// item, but replacing that preset must neither delete nor reclassify the local input.
func presetWithLocalSlots(preset, current any) []any {
	out := []any{}
	for _, raw := range store.Array(preset) {
		if _, ok := raw.(string); !ok {
			row := store.Clone(store.Object(raw))
			delete(row, "environment_local")
			raw = row
		}
		out = append(out, raw)
	}
	for _, raw := range store.Array(current) {
		if store.Bool(store.Object(raw)["environment_local"]) {
			out = append(out, raw)
		}
	}
	return out
}

func saveSlotDeclarations(ctx context.Context, tx *sql.Tx, env, actor int64, entries []any) error {
	if _, err := tx.ExecContext(ctx, "UPDATE environments SET required_resources=$1,version=version+1,updated_at=CURRENT_TIMESTAMP,updated_by=$2 WHERE id=$3", store.JSON(entries), actor, env); err != nil {
		return err
	}
	return seedResourceSlots(ctx, tx, env)
}

func (s *Server) addEnvironmentSlot(q *Request) (any, error) {
	if !q.User.In("environment", q.ID(), "environment.config") {
		return nil, forbidden()
	}
	body, err := q.Body()
	if err != nil {
		return nil, err
	}
	var item contracts.ResourceSlotWrite
	decoder := json.NewDecoder(strings.NewReader(store.JSON(body)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&item); err != nil || body["required"] == nil || delivery.ResourceTypes[item.Type] == nil {
		return nil, invalid("请选择支持的资源类型和是否必需")
	}
	item.Name = strings.TrimSpace(item.Name)
	if item.Name != "" {
		if utf8.RuneCountInString(item.Name) > 253 {
			return nil, invalid("指定实例名称过长")
		}
		if err := validateResourceName(item.Type, item.Name); err != nil {
			return nil, err
		}
	}
	key := resourceRequirementKey(item.Type, item.Name)
	ctx, env := q.Context(), q.ID()
	created := false
	err = s.DB.Tx(ctx, func(tx *sql.Tx) error {
		r, err := store.One(ctx, tx, "SELECT required_resources,platform FROM environments WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", env)
		if err != nil {
			return err
		}
		entries := store.Array(r["required_resources"])
		for _, raw := range entries {
			decl := store.Object(raw)
			if resourceRequirementKey(resourceDeclaration(raw)) == key && store.Bool(decl["environment_local"]) && store.Bool(decl["required"]) == item.Required {
				return nil
			}
		}
		for _, req := range requirements(entries, store.String(r["platform"])) {
			if req.Key == key {
				return conflict("已有此资源项，同类型需要多项时请填写名称区分")
			}
		}
		created = true
		entries = append(entries, store.Row{"type": item.Type, "name": item.Name, "required": item.Required, "environment_local": true})
		return saveSlotDeclarations(ctx, tx, env, q.User.ID(), entries)
	})
	if err != nil {
		return nil, err
	}
	if created {
		q.Audit("environment.slot.add", env)
	}
	return contracts.ResourceSlotChange{Key: key}, nil
}

func (s *Server) removeEnvironmentSlot(q *Request) (any, error) {
	if !q.User.In("environment", q.ID(), "environment.config") {
		return nil, forbidden()
	}
	ctx, env := q.Context(), q.ID()
	var key string
	err := s.DB.Tx(ctx, func(tx *sql.Tx) error {
		r, err := store.One(ctx, tx, "SELECT required_resources,platform FROM environments WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", env)
		if err != nil {
			return err
		}
		slot, err := store.One(ctx, tx, "SELECT requirement FROM environment_resource_slots WHERE environment_id=$1 AND id=$2", env, store.Int(q.R.PathValue("slot")))
		if err != nil {
			return err
		}
		key = store.String(slot["requirement"])
		entries, kept := store.Array(r["required_resources"]), []any{}
		for _, raw := range entries {
			if resourceRequirementKey(resourceDeclaration(raw)) != key || !store.Bool(store.Object(raw)["environment_local"]) {
				kept = append(kept, raw)
			}
		}
		if len(entries) == len(kept) {
			return conflict("只能移除本环境添加的资源项")
		}
		if err := saveSlotDeclarations(ctx, tx, env, q.User.ID(), kept); err != nil {
			return err
		}
		for _, req := range requirements(kept, store.String(r["platform"])) {
			if req.Key == key {
				return nil // An active preset still owns the same requirement and selection.
			}
		}
		if _, err = tx.ExecContext(ctx, "DELETE FROM environment_selections WHERE environment_id=$1 AND requirement=$2", env, key); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "UPDATE environment_requests SET version=version+1 WHERE environment_id=$1", env); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "DELETE FROM environment_resource_slots WHERE environment_id=$1 AND requirement=$2", env, key)
		return err
	})
	if err != nil {
		return nil, err
	}
	q.Audit("environment.slot.remove", env)
	return contracts.ResourceSlotChange{Key: key}, nil
}
