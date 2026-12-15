package client

import (
	"context"
	"time"

	"github.com/aronk11/correlux/internal/kube/discovery"
	"github.com/aronk11/correlux/internal/kube/resources"
)

// GetObject fetches one object of any kind — native or custom.
func (f *Factory) GetObject(
	ctx context.Context,
	contextName string,
	res discovery.Resource,
	namespace, name string,
) (*resources.Object, error) {
	cs, err := f.Clientset(contextName)
	if err != nil {
		return nil, err
	}
	target := resources.Target{GVR: res.GVR, Namespaced: res.Namespaced}
	return resources.Get(ctx, cs.Discovery().RESTClient(), target, namespace, name)
}

// Scale sets the replica count of a workload.
func (f *Factory) Scale(
	ctx context.Context,
	contextName string,
	res discovery.Resource,
	namespace, name string,
	replicas int32,
) error {
	cs, err := f.Clientset(contextName)
	if err != nil {
		return err
	}
	target := resources.Target{GVR: res.GVR, Namespaced: res.Namespaced}
	return resources.Scale(ctx, cs.Discovery().RESTClient(), target, namespace, name, replicas)
}

// CordonNode marks a node schedulable or unschedulable.
func (f *Factory) CordonNode(
	ctx context.Context,
	contextName string,
	res discovery.Resource,
	name string,
	unschedulable bool,
) error {
	cs, err := f.Clientset(contextName)
	if err != nil {
		return err
	}
	target := resources.Target{GVR: res.GVR, Namespaced: res.Namespaced}
	return resources.Cordon(ctx, cs.Discovery().RESTClient(), target, name, unschedulable)
}

// DeleteObject removes one object of any kind.
func (f *Factory) DeleteObject(
	ctx context.Context,
	contextName string,
	res discovery.Resource,
	namespace, name string,
	opts resources.DeleteOptions,
) error {
	cs, err := f.Clientset(contextName)
	if err != nil {
		return err
	}
	target := resources.Target{GVR: res.GVR, Namespaced: res.Namespaced}
	return resources.Delete(ctx, cs.Discovery().RESTClient(), target, namespace, name, opts)
}

// RestartWorkload rolls a workload by stamping its pod template.
func (f *Factory) RestartWorkload(
	ctx context.Context,
	contextName string,
	res discovery.Resource,
	namespace, name string,
	at time.Time,
) error {
	cs, err := f.Clientset(contextName)
	if err != nil {
		return err
	}
	target := resources.Target{GVR: res.GVR, Namespaced: res.Namespaced}
	return resources.Restart(ctx, cs.Discovery().RESTClient(), target, namespace, name, at)
}

// UpdateObject replaces an object with an edited document.
func (f *Factory) UpdateObject(
	ctx context.Context,
	contextName string,
	res discovery.Resource,
	namespace, name string,
	document []byte,
) (*resources.Object, error) {
	cs, err := f.Clientset(contextName)
	if err != nil {
		return nil, err
	}
	target := resources.Target{GVR: res.GVR, Namespaced: res.Namespaced}
	return resources.Update(ctx, cs.Discovery().RESTClient(), target, namespace, name, document)
}

// PatchObject applies a reviewed merge patch to one discovered resource.
func (f *Factory) PatchObject(ctx context.Context, contextName string, res discovery.Resource, namespace, name string, patch []byte) (*resources.Object, error) {
	cs, err := f.Clientset(contextName)
	if err != nil {
		return nil, err
	}
	return resources.MergePatch(ctx, cs.Discovery().RESTClient(), resources.Target{GVR: res.GVR, Namespaced: res.Namespaced}, namespace, name, patch)
}

// PatchSubresource applies a reviewed merge patch to a subresource of one
// object; an empty subresource is the object itself.
func (f *Factory) PatchSubresource(ctx context.Context, contextName string, res discovery.Resource, namespace, name, subresource string, patch []byte) (*resources.Object, error) {
	cs, err := f.Clientset(contextName)
	if err != nil {
		return nil, err
	}
	return resources.MergePatchSubresource(ctx, cs.Discovery().RESTClient(), resources.Target{GVR: res.GVR, Namespaced: res.Namespaced}, namespace, name, subresource, patch)
}

// CreateObject posts a new object of one discovered resource.
func (f *Factory) CreateObject(ctx context.Context, contextName string, res discovery.Resource, namespace string, document []byte) (*resources.Object, error) {
	cs, err := f.Clientset(contextName)
	if err != nil {
		return nil, err
	}
	return resources.Create(ctx, cs.Discovery().RESTClient(), resources.Target{GVR: res.GVR, Namespaced: res.Namespaced}, namespace, document)
}
