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

func sameImmutableImage(actual, desired string) bool {
	haveRepo, haveDigest := immutableImageReference(actual)
	wantRepo, wantDigest := immutableImageReference(desired)
	return haveDigest != "" && haveDigest == wantDigest && haveRepo == wantRepo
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
		repo, digest := immutableImageReference(store.String(current["image"]))
		return store.Digest([]any{store.Object(live["metadata"])["uid"], repo, digest})
	}
	return releaseObjectState(live)
}

func releaseImageChange(live, desired store.Row, image string) (*bool, bool) {
	_, digest := immutableImageReference(image)
	if digest == "" {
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
		allMatch = allMatch && sameImmutableImage(currentImage, image)
		_, currentDigest := immutableImageReference(currentImage)
		if currentDigest == "" {
			continue
		}
		differs := currentDigest != digest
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
