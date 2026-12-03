package server

import (
	"context"
	"fmt"
	"strings"

	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

const (
	releaseEffectUnknown  = "unknown"
	releaseEffectUpdate   = "update"
	releaseEffectNoChange = "no_change"
)

type releaseObservation struct {
	effect       string
	imageChanged *bool
	objects      map[string]observedReleaseObject
}

type observedReleaseObject struct {
	uid, state string
}

func immutableImageReference(ref string) (string, string) {
	repo, digest, _ := strings.Cut(ref, "@")
	if i := strings.LastIndex(repo, ":"); i > strings.LastIndex(repo, "/") {
		repo = repo[:i]
	}
	if !imageSHA256.MatchString(digest) {
		digest = ""
	}
	return repo, digest
}

// imageIdentity splits an image reference into its repository and the version it pins: the digest when there is one,
// otherwise the tag. Releases since .20261202.3 reference the version (registry/org/repo:tag) like the site workloads
// and the reference platform's releases; older release records reference the digest.
func imageIdentity(ref string) (repo, version string) {
	repo, digest := immutableImageReference(ref)
	if digest != "" {
		return repo, digest
	}
	name, _, _ := strings.Cut(ref, "@")
	if i := strings.LastIndex(name, ":"); i > strings.LastIndex(name, "/") {
		return repo, name[i+1:]
	}
	return repo, ""
}

// versionMovedMessage explains a registry digest that no longer matches the build: a version reference was pushed
// again (or a digest reference is missing).
func versionMovedMessage(image, digest string) string {
	if _, version := imageIdentity(image); version != "" && !imageSHA256.MatchString(version) {
		return "镜像版本 " + version + " 在仓库中已指向其他镜像，与构建记录的摘要 " + digest + " 不一致，可能已被重新推送，请重新构建或选择其他版本"
	}
	return "仓库中的镜像摘要不一致：" + image + "，需要 " + digest
}

// versionImage is the reference a release writes into the workload: the build's version in the target location.
func versionImage(host, organization, repository, tag string) string {
	return host + "/" + organization + "/" + repository + ":" + tag
}

// sameImmutableImage reports whether a live container already runs the release image: the same digest for digest
// references, the same repository and version for version references.
func sameImmutableImage(actual, desired string) bool {
	haveRepo, haveVersion := imageIdentity(actual)
	wantRepo, wantVersion := imageIdentity(desired)
	return wantVersion != "" && haveVersion == wantVersion && haveRepo == wantRepo
}

func workloadAnnotations(obj store.Row) store.Row {
	return store.Object(store.Object(store.Object(store.Object(obj["spec"])["template"])["metadata"])["annotations"])
}

func setWorkloadReleaseID(obj store.Row, id any) {
	template := store.Object(store.Object(obj["spec"])["template"])
	meta := store.Object(template["metadata"])
	annotations := store.Object(meta["annotations"])
	annotations["swr-builder/deployment-id"] = id
	meta["annotations"] = annotations
	template["metadata"] = meta
}

func releaseObjectState(obj store.Row) string {
	obj = store.Clone(obj)
	delete(obj, "status")
	meta := store.Object(obj["metadata"])
	for _, key := range []string{"resourceVersion", "generation", "managedFields", "creationTimestamp"} {
		delete(meta, key)
	}
	return store.Digest(obj)
}

func observedObjectState(live, desired store.Row) string {
	if store.Bool(desired["x-swr-image-only"]) {
		target := store.Object(store.Array(podSpec(desired)["containers"])[0])
		current := targetContainer(live, store.String(target["name"]))
		repo, version := imageIdentity(store.String(current["image"]))
		return store.Digest([]any{store.Object(live["metadata"])["uid"], repo, version})
	}
	return releaseObjectState(live)
}

func releaseImageChange(live, desired store.Row, image string) (*bool, bool) {
	_, version := imageIdentity(image)
	if version == "" {
		return nil, false
	}
	var changed *bool
	allMatch := true
	found := false
	for _, raw := range store.Array(podSpec(desired)["containers"]) {
		container := store.Object(raw)
		if container["image"] != image {
			continue
		}
		found = true
		current := targetContainer(live, store.String(container["name"]))
		currentImage := store.String(current["image"])
		same := sameImmutableImage(currentImage, image)
		allMatch = allMatch && same
		if _, currentVersion := imageIdentity(currentImage); currentVersion == "" {
			continue
		}
		differs := !same
		if differs {
			return &differs, false
		}
		changed = &differs
	}
	return changed, allMatch && found
}

// Kubernetes evaluates the intended apply with its existing field ownership and defaults.
// The operation marker is reused when comparing an already-applied workload.
func projectReleaseObject(ctx context.Context, k *delivery.KubeClient, live, desired store.Row) (bool, error) {
	candidate := store.Clone(desired)
	store.Object(candidate["metadata"])["resourceVersion"] = store.Object(live["metadata"])["resourceVersion"]
	if delivery.IsWorkload(candidate["kind"]) {
		if id := workloadAnnotations(live)["swr-builder/deployment-id"]; id != nil {
			setWorkloadReleaseID(candidate, id)
		}
		for _, group := range []string{"containers", "initContainers"} {
			liveImages := map[string]string{}
			for _, v := range store.Array(podSpec(live)[group]) {
				c := store.Object(v)
				liveImages[store.String(c["name"])] = store.String(c["image"])
			}
			for _, v := range store.Array(podSpec(candidate)[group]) {
				c := store.Object(v)
				image := liveImages[store.String(c["name"])]
				if sameImmutableImage(image, store.String(c["image"])) {
					c["image"] = image
				}
			}
		}
	}
	admitted, _, err := k.DryRunResult(ctx, candidate, false)
	if err != nil {
		return false, err
	}
	return releaseObjectState(live) == releaseObjectState(admitted), nil
}

func (s *Server) observeImageRelease(ctx context.Context, k *delivery.KubeClient, objects []store.Row, image string, hasRemovals bool) (releaseObservation, error) {
	result := releaseObservation{effect: releaseEffectUnknown, objects: map[string]observedReleaseObject{}}
	ordered := make([]store.Row, 0, len(objects))
	for _, obj := range objects {
		if delivery.IsWorkload(obj["kind"]) {
			ordered = append(ordered, obj)
		}
	}
	for _, obj := range objects {
		if !delivery.IsWorkload(obj["kind"]) {
			ordered = append(ordered, obj)
		}
	}
	for _, obj := range ordered {
		key := objectKey(obj)
		live, err := k.ReadObject(ctx, obj)
		if err != nil {
			return result, err
		}
		if live == nil {
			result.effect = releaseEffectUpdate
			return result, nil
		}
		if err = delivery.ValidateApplyTarget(live, obj, false); err != nil {
			return result, err
		}
		if delivery.IsWorkload(obj["kind"]) {
			var sameImage bool
			result.imageChanged, sameImage = releaseImageChange(live, obj, image)
			if !sameImage {
				result.effect = releaseEffectUpdate
				return result, nil
			}
		}
		if hasRemovals {
			result.effect = releaseEffectUpdate
			return result, nil
		}
		uid := store.String(store.Object(live["metadata"])["uid"])
		if uid == "" {
			return result, fmt.Errorf("%s 缺少线上 UID", key)
		}
		if !store.Bool(obj["x-swr-image-only"]) {
			desired, err := s.materialize(ctx, obj)
			if err != nil {
				return result, err
			}
			same, err := projectReleaseObject(ctx, k, live, desired)
			if err != nil {
				return result, err
			}
			if !same {
				result.effect = releaseEffectUpdate
				return result, nil
			}
		}
		result.objects[key] = observedReleaseObject{uid, observedObjectState(live, obj)}
	}
	result.effect = releaseEffectNoChange
	return result, nil
}

func (o releaseObservation) recheck(ctx context.Context, k *delivery.KubeClient, objects []store.Row, workload store.Row) error {
	for _, obj := range objects {
		key := objectKey(obj)
		live := workload
		if !delivery.IsWorkload(obj["kind"]) {
			var err error
			live, err = k.ReadObject(ctx, obj)
			if err != nil {
				return err
			}
		}
		if live == nil || observedObjectState(live, obj) != o.objects[key].state {
			return conflict(key + " 在发布核对期间发生变化，请重新预览")
		}
		if err := delivery.ValidateApplyTarget(live, obj, false); err != nil {
			return err
		}
	}
	return nil
}
