package workloads

import (
	"context"
	"sync"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	"github.com/aronk11/correlux/internal/domain/application"
)

// namespaceTTL is how long a namespace's labels are believed. The dashboard
// can reload twice a second and a namespace is relabelled a few times a
// year; asking each time was two requests a second for an answer that does
// not change.
const namespaceTTL = time.Minute

type namespaceKey struct {
	cs        kubernetes.Interface
	namespace string
}

type namespaceEntry struct {
	metas []application.Meta
	at    time.Time
}

var namespaceCache sync.Map // namespaceKey → namespaceEntry

// namespaceLabels returns the namespaces in scope with their labels.
//
// The answer is cached, and a failed read returns the last good one rather
// than nothing. Without that, one timed-out request among hundreds emptied
// the team and environment of every application for a refresh: the columns
// vanished and came back, and a dashboard grouped by team reshuffled itself
// under the reader for no reason the cluster could give.
func namespaceLabels(ctx context.Context, cs kubernetes.Interface, opts Options) []application.Meta {
	key := namespaceKey{cs, opts.Namespace}
	var previous namespaceEntry
	if cached, ok := namespaceCache.Load(key); ok {
		if entry, ok := cached.(namespaceEntry); ok {
			previous = entry
			if time.Since(previous.at) < namespaceTTL {
				return previous.metas
			}
		}
	}

	metas, err := readNamespaces(ctx, cs, opts)
	if err != nil && ctx.Err() != nil {
		// The reader moved on mid-request. That says nothing about the
		// namespace, and must not be remembered as if it did.
		return previous.metas
	}
	if err != nil {
		// Believe the old answer a while longer; an account that may never
		// read namespaces is then asked once a minute, not twice a second.
		previous.at = time.Now()
		namespaceCache.Store(key, previous)
		return previous.metas
	}
	namespaceCache.Store(key, namespaceEntry{metas: metas, at: time.Now()})
	return metas
}

func readNamespaces(ctx context.Context, cs kubernetes.Interface, opts Options) ([]application.Meta, error) {
	if opts.Namespace != "" {
		ns, err := cs.CoreV1().Namespaces().Get(ctx, opts.Namespace, metav1.GetOptions{})
		if err != nil {
			return nil, err
		}
		return []application.Meta{meta("Namespace", ns.ObjectMeta)}, nil
	}
	var out []application.Meta
	_, err := page(ctx, opts, func(ctx context.Context, o metav1.ListOptions) (string, error) {
		l, err := cs.CoreV1().Namespaces().List(ctx, o)
		if err != nil {
			return "", err
		}
		for i := range l.Items {
			out = append(out, meta("Namespace", l.Items[i].ObjectMeta))
		}
		return l.Continue, nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// Forget drops everything remembered about one cluster: its namespaces'
// labels and the kinds it said it does not serve. It is what a refresh the
// user asked for does first — "read it again" must not be answered from a
// minute ago.
func Forget(cs kubernetes.Interface) {
	namespaceCache.Range(func(key, _ any) bool {
		if k, ok := key.(namespaceKey); ok && k.cs == cs {
			namespaceCache.Delete(key)
		}
		return true
	})
	routesAbsent.Range(func(key, _ any) bool {
		if k, ok := key.(absentKey); ok && k.cs == cs {
			routesAbsent.Delete(key)
		}
		return true
	})
}
