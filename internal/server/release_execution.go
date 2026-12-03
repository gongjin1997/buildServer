package server

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

const releaseCandidates = `SELECT * FROM deployments d WHERE d.status='queued' AND NOT EXISTS
	(SELECT 1 FROM deployments a WHERE a.id<>d.id AND (a.service_id=d.service_id OR
	(d.release_target_key<>'' AND a.release_target_key=d.release_target_key)) AND
	(a.status IN ('applying','verifying','unknown') OR (a.id<d.id AND a.status IN ('pending_approval','queued'))))
	ORDER BY d.id LIMIT 1 FOR UPDATE OF d SKIP LOCKED`

const releaseLeasePredicate = "id=$1 AND lease_owner=$2 AND fencing_token=$3 AND lease_until>CURRENT_TIMESTAMP AND status IN ('applying','verifying')"
const releaseHasDispatch = "EXISTS(SELECT 1 FROM deployment_execution_steps p WHERE p.deployment_id=d.id AND p.state<>'rejected')"
const releaseNeedsReconciliation = "(release_phase='recovering' OR (release_phase<>'planned' AND started_at IS NOT NULL) OR " + releaseHasDispatch + ")"

func deploymentPermission(kind any) string {
	switch kind {
	case "rollback":
		return "service.rollback"
	case "restart":
		return "service.operate"
	default:
		return "service.deploy"
	}
}

func (s *Server) canResumeDeployment(q *Request, d store.Row) bool {
	return d["status"] == "unknown" && q.User.ForApp(store.Int(d["namespace_id"]), store.Int(d["app_id"]), store.Int(d["project_id"]), deploymentPermission(d["kind"]), d["environment"]) &&
		(store.Int(d["created_by"]) == q.User.ID() || q.User.Can("platform.admin"))
}

// canResolveDeployment：待核对发布的另一个出口（REL-02）。人工核对集群后确认失败，
// 发布转为 failed，不推进当前生效发布，回滚与新发布即可继续。
func (s *Server) canResolveDeployment(q *Request, d store.Row) bool {
	return s.canResumeDeployment(q, d) && d["lease_owner"] == nil
}

func (s *Server) resolveDeployment(q *Request) (any, error) {
	m, err := q.Body()
	if err != nil {
		return nil, err
	}
	comment := strings.TrimSpace(store.String(m["comment"]))
	if comment == "" || len([]rune(comment)) > 2000 {
		return nil, invalid("请填写 1–2000 字的核对结论")
	}
	ctx := q.Context()
	err = s.DB.Tx(ctx, func(tx *sql.Tx) error {
		d, err := store.One(ctx, tx, "SELECT * FROM deployments WHERE id=$1 FOR UPDATE", q.ID())
		if err != nil {
			return err
		}
		if !q.User.In("namespace", store.Int(d["namespace_id"]), "deploy.view") {
			return forbidden()
		}
		if d["status"] != "unknown" {
			return conflict("发布不处于待核对状态")
		}
		if d["lease_owner"] != nil {
			return conflict("发布仍持有执行租约，请稍后再核对")
		}
		if !s.canResolveDeployment(q, d) {
			return forbidden()
		}
		if _, err = tx.ExecContext(ctx, "UPDATE deployments SET status='failed',release_phase='reconciled',error=$2,finished_at=CURRENT_TIMESTAMP WHERE id=$1 AND status='unknown' AND lease_owner IS NULL", q.ID(), "人工核对："+comment); err != nil {
			return err
		}
		fields := store.Row{"object_name": d["target_name"], "scope_type": "namespace", "scope_id": d["namespace_id"], "deployment_id": q.ID(), "result": "failed"}
		return insertAudit(ctx, tx, q.User, "deployment.resolve", store.String(q.ID()), q.ClientIP(), auditContext(fields))
	})
	if err != nil {
		return nil, err
	}
	return store.Row{"id": q.ID(), "status": "failed"}, nil
}

func (s *Server) resumeDeployment(q *Request) (any, error) {
	ctx := q.Context()
	batch, err := s.DB.One(ctx, "SELECT release_id FROM config_release_items WHERE deployment_id=$1", q.ID())
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	err = s.DB.Tx(ctx, func(tx *sql.Tx) error {
		if batch != nil {
			rel, err := store.One(ctx, tx, "SELECT id,environment_id,status FROM config_releases WHERE id=$1 FOR UPDATE", batch["release_id"])
			if err != nil {
				return err
			}
			if rel["status"] == "failed" {
				other, err := store.Query(ctx, tx, "SELECT id FROM config_releases WHERE environment_id=$1 AND status='running' AND id<>$2 LIMIT 1", rel["environment_id"], rel["id"])
				if err != nil {
					return err
				}
				if len(other) > 0 {
					return conflict("当前环境已有进行中的配置发布批次，请等待其结束后再恢复")
				}
			}
			if _, err := store.One(ctx, tx, "SELECT id FROM config_release_items WHERE deployment_id=$1 FOR UPDATE", q.ID()); err != nil {
				return err
			}
		}
		d, err := store.One(ctx, tx, "SELECT * FROM deployments WHERE id=$1 FOR UPDATE", q.ID())
		if err != nil {
			return err
		}
		if !s.canResumeDeployment(q, d) {
			return forbidden()
		}
		if !s.current().General.DeployEnabled {
			return conflict("发布已关闭")
		}
		if _, err := store.One(ctx, tx, "SELECT id FROM services WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", d["service_id"]); errors.Is(err, sql.ErrNoRows) {
			return conflict("服务已移入回收站，请先恢复服务，或将此发布标记为失败")
		} else if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "UPDATE deployments SET status='queued',release_phase='recovering',error='',finished_at=NULL WHERE id=$1", q.ID()); err != nil || batch == nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "UPDATE config_release_items SET status='deploying',message='',finished_at=NULL WHERE deployment_id=$1", q.ID()); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "UPDATE config_releases SET status='running',finished_at=NULL WHERE id=$1 AND status='failed'", batch["release_id"])
		return err
	})
	if err != nil {
		return nil, err
	}
	q.Audit("deployment.resume", q.ID())
	return store.Row{"id": q.ID(), "status": "queued"}, nil
}

type releaseStepJournal struct {
	server    *Server
	ctx       context.Context
	id, token int64
	steps     map[string]store.Row
}

func (s *Server) releaseJournal(ctx context.Context, id, token int64) (*releaseStepJournal, error) {
	rows, err := s.DB.Query(ctx, "SELECT object_key,action,state,uid FROM deployment_execution_steps WHERE deployment_id=$1", id)
	if err != nil {
		return nil, err
	}
	j := &releaseStepJournal{server: s, ctx: ctx, id: id, token: token, steps: map[string]store.Row{}}
	for _, row := range rows {
		j.steps[store.String(row["action"])+"/"+store.String(row["object_key"])] = row
	}
	return j, nil
}

func (j *releaseStepJournal) progress() bool {
	for _, step := range j.steps {
		if step["state"] != "rejected" {
			return true
		}
	}
	return false
}

func (j *releaseStepJournal) step(object store.Row, action string) store.Row {
	return j.steps[action+"/"+objectKey(object)]
}

func (j *releaseStepJournal) write(object store.Row, action, state, uid string) error {
	key := objectKey(object)
	err := j.server.DB.Tx(j.ctx, func(tx *sql.Tx) error {
		_, err := store.One(j.ctx, tx, "SELECT id FROM deployments WHERE "+releaseLeasePredicate+" FOR UPDATE", j.id, j.server.WorkerID, j.token)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("发布租约已失效")
		}
		if err != nil {
			return err
		}
		result, err := tx.ExecContext(j.ctx, "UPDATE deployment_execution_steps SET state=$1,uid=$2,updated_at=CURRENT_TIMESTAMP WHERE deployment_id=$3 AND object_key=$4 AND action=$5", state, uid, j.id, key, action)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil || n != 0 {
			return err
		}
		_, err = tx.ExecContext(j.ctx, "INSERT INTO deployment_execution_steps(deployment_id,object_key,action,state,uid,updated_at) VALUES($1,$2,$3,$4,$5,CURRENT_TIMESTAMP)", j.id, key, action, state, uid)
		return err
	})
	if err == nil {
		j.steps[action+"/"+key] = store.Row{"state": state, "uid": uid}
	}
	return err
}

func (j *releaseStepJournal) current(ctx context.Context, k *delivery.KubeClient, obj store.Row) (store.Row, error) {
	path, err := delivery.ObjectPath(obj)
	if err != nil {
		return nil, err
	}
	live, err := k.Do(ctx, "GET", path, nil)
	var status *delivery.KubeError
	if errors.As(err, &status) && status.Status == 404 {
		return nil, nil
	}
	return live, err
}

// For non-atomic requests, compare read-back with the pinned fields before reusing a receipt. A write that may
// not have completed is replayed: server-side apply is idempotent, while a read-back can only show that the
// desired fields are present, not that keys or list items this release removes are gone. Takeover writes pin
// the live object version and cannot be replayed, so they keep the read-back match.
func (j *releaseStepJournal) reconcileApply(ctx context.Context, k *delivery.KubeClient, obj store.Row, pinned bool) (string, bool, error) {
	step := j.step(obj, "apply")
	if step == nil || step["state"] == "rejected" {
		return "", false, nil
	}
	live, err := j.current(ctx, k, obj)
	if err != nil {
		return "", false, err
	}
	uid := store.String(store.Object(live["metadata"])["uid"])
	if old := store.String(step["uid"]); old != "" && uid != old {
		return "", false, conflict(objectKey(obj) + " 的 UID 与下发回执不一致")
	}
	if uid != "" && (step["state"] == "applied" || pinned) && releaseObjectMatches(live, obj) {
		return uid, true, nil
	}
	if step["state"] == "applied" {
		return "", false, conflict(objectKey(obj) + " 已下发的字段发生变化，请核对集群")
	}
	return uid, false, nil
}

func releaseObjectMatches(live, desired store.Row) bool {
	if store.Bool(desired["x-swr-image-only"]) {
		containers := store.Array(podSpec(desired)["containers"])
		if len(containers) == 0 {
			return false
		}
		c := store.Object(containers[0])
		if targetContainer(live, store.String(c["name"]))["image"] != c["image"] {
			return false
		}
		wanted := store.Object(store.Object(store.Object(desired["spec"])["template"])["metadata"])
		ann := store.Object(wanted["annotations"])
		if len(ann) > 0 {
			actual := store.Object(store.Object(store.Object(store.Object(live["spec"])["template"])["metadata"])["annotations"])
			return includesReleaseFields(actual, ann)
		}
		return true
	}
	want := store.Clone(desired)
	delete(want, "x-swr-native-object")
	delete(store.Object(want["metadata"]), "uid")
	delete(store.Object(want["metadata"]), "resourceVersion")
	return includesReleaseFields(live, want)
}

func parseKubeQuantityValue(raw string) (float64, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, false
	}
	suffixes := []struct {
		unit string
		mult float64
	}{
		{"Ki", 1024}, {"Mi", 1024 * 1024}, {"Gi", 1024 * 1024 * 1024}, {"Ti", 1024 * 1024 * 1024 * 1024},
		{"k", 1e3}, {"M", 1e6}, {"G", 1e9}, {"T", 1e12}, {"m", 1e-3},
	}
	mult := 1.0
	for _, suf := range suffixes {
		if strings.HasSuffix(s, suf.unit) {
			s = strings.TrimSuffix(s, suf.unit)
			mult = suf.mult
			break
		}
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, false
	}
	return v * mult, true
}

func kubeItemKey(item any) (string, string) {
	m := store.Object(item)
	for _, k := range []string{"name", "mountPath", "containerPort", "port"} {
		if v := store.String(m[k]); v != "" {
			return k, v
		}
	}
	return "", ""
}

// Resource quantities (container requests/limits, HPA average values, volume sizes) compare by value, since the
// API server normalizes them (0.5 → 500m, 1024Mi → 1Gi). Every other string compares exactly.
var releaseQuantityKeys = map[string]bool{"requests": true, "limits": true, "averageValue": true, "storage": true}

func includesReleaseFields(actual, expected any) bool {
	return includesReleaseValue(actual, expected, false)
}

func includesReleaseValue(actual, expected any, quantity bool) bool {
	switch want := expected.(type) {
	case store.Row:
		return includesReleaseValue(actual, map[string]any(want), quantity)
	case map[string]any:
		have := store.Object(actual)
		for key, value := range want {
			if !includesReleaseValue(have[key], value, quantity || releaseQuantityKeys[key]) {
				return false
			}
		}
		return true
	case []any:
		have := store.Array(actual)
		if len(want) > len(have) {
			return false
		}
		for i, value := range want {
			if includesReleaseValue(have[i], value, quantity) {
				continue
			}
			// Fallback to keyed list matching for K8s lists reordered by controllers/admission webhooks (env, volumes, ports, mounts).
			keyField, keyVal := kubeItemKey(value)
			if keyField == "" {
				return false
			}
			matched := false
			for _, candidate := range have {
				if store.String(store.Object(candidate)[keyField]) == keyVal && includesReleaseValue(candidate, value, quantity) {
					matched = true
					break
				}
			}
			if !matched {
				return false
			}
		}
		return true
	default:
		if store.Digest(actual) == store.Digest(expected) {
			return true
		}
		if aStr, aOK := actual.(string); aOK && quantity {
			if eStr, eOK := expected.(string); eOK {
				if av, okA := parseKubeQuantityValue(aStr); okA {
					if ev, okE := parseKubeQuantityValue(eStr); okE && math.Abs(av-ev) <= 1e-6*math.Max(1, math.Abs(ev)) {
						return true
					}
				}
			}
		}
		return false
	}
}

func (j *releaseStepJournal) reconcileDelete(ctx context.Context, k *delivery.KubeClient, obj store.Row) (bool, error) {
	step := j.step(obj, "delete")
	if step == nil {
		return false, nil
	}
	live, err := j.current(ctx, k, obj)
	if err != nil {
		return false, err
	}
	if live == nil {
		return true, nil
	}
	if step["state"] == "deleted" || store.Object(live["metadata"])["uid"] != step["uid"] {
		return false, conflict(objectKey(obj) + " 在清理期间已替换，请核对集群")
	}
	return false, nil
}

// deletionAcceptGrace is how long an accepted deletion (deletionTimestamp set) is watched before it is reported as
// accepted rather than finished.
var deletionAcceptGrace = 10 * time.Second

// waitForDeletion waits until a deleted object is gone. Objects with finalizers (CCE ELB Ingresses and
// LoadBalancer Services) can take minutes; once the API server has accepted the deletion (deletionTimestamp set,
// same UID) for a short while, the deletion is reported as accepted instead of failing the release.
func (j *releaseStepJournal) waitForDeletion(k *delivery.KubeClient, object store.Row, expectedUID string) (accepted bool, err error) {
	ctx, cancel := context.WithTimeout(j.ctx, 30*time.Second)
	defer cancel()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	start := time.Now()
	for {
		live, err := j.current(ctx, k, object)
		if err != nil || live == nil {
			return false, err
		}
		meta := store.Object(live["metadata"])
		if meta["uid"] != expectedUID {
			return false, conflict(objectKey(object) + " 在清理期间已替换")
		}
		if meta["deletionTimestamp"] != nil && time.Since(start) >= deletionAcceptGrace {
			return true, nil
		}
		select {
		case <-ctx.Done():
			return false, fmt.Errorf("%s 删除尚未确认", objectKey(object))
		case <-tick.C:
		}
	}
}

func orderReleaseObjects(objects []store.Row) {
	rank := func(o store.Row) int {
		switch o["kind"] {
		// Pods cannot be created until the ServiceAccount they name exists.
		case "ConfigMap", "Secret", "ServiceAccount":
			return 0
		case "Service":
			return 1
		case "Deployment", "DaemonSet":
			return 2
		default:
			return 3
		}
	}
	sort.SliceStable(objects, func(i, j int) bool { return rank(objects[i]) < rank(objects[j]) })
}
