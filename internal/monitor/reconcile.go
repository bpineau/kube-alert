// Package monitor detects Pod and Node failures and checks Kubernetes API server readiness.
package monitor

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
)

// Send delivers an alert title and message.
type Send func(context.Context, string, string) error

type alert struct {
	uid     types.UID
	message string
}

type watcher[T client.Object] struct {
	reader client.Reader
	kind   string
	object func() T
	health func(T, time.Time) (string, time.Duration)
	now    func() time.Time
	send   Send
	// Each controller has one worker. Only outstanding alerts occupy memory.
	sent map[client.ObjectKey]alert
}

func newWatcher[T client.Object](reader client.Reader, kind string, object func() T,
	health func(T, time.Time) (string, time.Duration), send Send,
) *watcher[T] {
	return &watcher[T]{
		reader: reader, kind: kind, object: object, health: health, now: time.Now,
		send: send, sent: make(map[client.ObjectKey]alert),
	}
}

func (w *watcher[T]) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	obj := w.object()
	key := req.NamespacedName
	if err := w.reader.Get(ctx, key, obj); err != nil {
		if apierrors.IsNotFound(err) {
			delete(w.sent, key)
			return ctrl.Result{}, nil
		}
		return ctrl.Result{}, err
	}
	message, delay := w.health(obj, w.now())
	current := alert{obj.GetUID(), message}
	switch {
	case message == "":
		delete(w.sent, key)
	case current != w.sent[key]:
		delete(w.sent, key)
		name := obj.GetName()
		if key.Namespace != "" {
			name = key.String()
		}
		if err := w.send(ctx, w.kind+" failure", name+": "+message); err != nil {
			return ctrl.Result{}, err
		}
		w.sent[key] = current
	}
	return ctrl.Result{RequeueAfter: delay}, nil
}

// Watch registers Pod and Node controllers and their cache readiness checks.
func Watch(ctx context.Context, mgr ctrl.Manager, send Send) error {
	pods := newWatcher(mgr.GetClient(), "Pod", func() *core.Pod { return &core.Pod{} },
		podHealth, send)
	nodes := newWatcher(mgr.GetClient(), "Node", func() *core.Node { return &core.Node{} },
		nodeHealth, send)
	if err := pods.register(ctx, mgr); err != nil {
		return err
	}
	return nodes.register(ctx, mgr)
}

func (w *watcher[T]) register(ctx context.Context, mgr ctrl.Manager) error {
	obj := w.object()
	informer, err := mgr.GetCache().GetInformer(ctx, obj, cache.BlockUntilSynced(false))
	if err != nil {
		return fmt.Errorf("create %s informer: %w", w.kind, err)
	}
	err = mgr.AddReadyzCheck(strings.ToLower(w.kind), func(*http.Request) error {
		if !informer.HasSynced() {
			return errors.New("waiting for initial cache sync")
		}
		return nil
	})
	if err != nil {
		return err
	}
	return ctrl.NewControllerManagedBy(mgr).
		For(obj).
		WithOptions(controller.Options{MaxConcurrentReconciles: 1}).
		WithEventFilter(predicate.ResourceVersionChangedPredicate{}).
		Complete(w)
}
