package monitor

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

func TestReconcileAlertLifecycle(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := core.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	p := oldPod(core.PodFailed)
	p.UID = "first"
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(p).Build()
	var attempts int
	send := func(_ context.Context, title, msg string) error {
		attempts++
		if title != "Pod failure" || !strings.Contains(msg, "default/example") {
			t.Fatalf("unexpected alert: %q, %q", title, msg)
		}
		if attempts == 1 {
			return errors.New("unavailable")
		}
		return nil
	}
	r := newWatcher(c, "Pod", func() *core.Pod { return &core.Pod{} }, podHealth, send)
	r.now = func() time.Time { return now }
	req := reconcile.Request{NamespacedName: client.ObjectKeyFromObject(p)}
	run := func(wantAttempts int, wantErr bool) {
		t.Helper()
		_, err := r.Reconcile(t.Context(), req)
		if attempts != wantAttempts || (err != nil) != wantErr {
			t.Fatalf("attempts=%d, error=%v", attempts, err)
		}
	}
	run(1, true)
	run(2, false)
	run(2, false)
	if err := c.Get(t.Context(), req.NamespacedName, p); err != nil {
		t.Fatal(err)
	}
	p.Status.Phase = core.PodRunning
	if err := c.Status().Update(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	run(2, false)
	p.Status.Phase = core.PodFailed
	if err := c.Status().Update(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	run(3, false)
	if err := c.Delete(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	p.ResourceVersion, p.UID = "", "replacement"
	if err := c.Create(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	run(4, false)
	if err := c.Delete(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	run(4, false)
	if len(r.sent) != 0 {
		t.Fatal("retained a deleted object's alert")
	}
}
