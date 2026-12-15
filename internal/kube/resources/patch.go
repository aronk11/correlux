package resources

import (
	"context"
	"errors"

	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/rest"
)

// MergePatch updates only the fields in a reviewed patch. Its resourceVersion
// precondition prevents a stale confirmation from overwriting newer intent.
func MergePatch(ctx context.Context, client rest.Interface, target Target, namespace, name string, body []byte) (*Object, error) {
	return MergePatchSubresource(ctx, client, target, namespace, name, "", body)
}

// MergePatchSubresource is MergePatch for a subresource of the object.
//
// Some controllers take their instructions from status rather than spec — an
// Argo Rollout is aborted there, a Certificate is renewed there — and where a
// kind serves status separately, a patch sent to the object itself has that
// part dropped without a word.
func MergePatchSubresource(ctx context.Context, client rest.Interface, target Target, namespace, name, subresource string, body []byte) (*Object, error) {
	if name == "" {
		return nil, errors.New("no object name given")
	}
	at := objectPath(target, namespace, name)
	if subresource != "" {
		at += "/" + subresource
	}
	raw, err := client.Patch(types.MergePatchType).AbsPath(at).SetHeader("Accept", "application/json").Body(body).DoRaw(ctx)
	if err != nil {
		return nil, err
	}
	return decodeObject(target, raw)
}

// Create posts a new object of any kind into a namespace, or into the cluster
// for a kind that has none.
func Create(ctx context.Context, client rest.Interface, target Target, namespace string, body []byte) (*Object, error) {
	raw, err := client.Post().
		AbsPath(path(target, namespace)).
		SetHeader("Accept", "application/json").
		SetHeader("Content-Type", "application/json").
		Body(body).
		DoRaw(ctx)
	if err != nil {
		return nil, err
	}
	return decodeObject(target, raw)
}
