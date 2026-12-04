package monitor

import (
	"strings"
	"testing"
	"time"

	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

var now = time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)

func oldPod(phase core.PodPhase) *core.Pod {
	p := &core.Pod{}
	p.Namespace, p.Name = "default", "example"
	p.CreationTimestamp = meta.NewTime(now.Add(-time.Hour))
	p.Status.Phase = phase
	return p
}

func TestPendingWithoutStartTime(t *testing.T) {
	p := oldPod(core.PodPending)
	p.Status.Conditions = []core.PodCondition{{
		Type: core.PodScheduled, Status: core.ConditionFalse, Reason: "Unschedulable",
		Message: "No nodes match the selector",
	}}
	p.CreationTimestamp = meta.NewTime(now.Add(-14 * time.Minute))
	if msg, delay := podHealth(p, now); msg != "" || delay != time.Minute {
		t.Fatalf("during grace period: %q, %v", msg, delay)
	}
	msg, delay := podHealth(p, now.Add(time.Minute))
	if !strings.Contains(msg, "No nodes match the selector") || delay != 0 {
		t.Fatalf("at deadline: %q, %v", msg, delay)
	}
}

func TestNodeConditions(t *testing.T) {
	for _, tt := range []struct {
		condition core.NodeConditionType
		status    core.ConditionStatus
		want      bool
	}{
		{core.NodeReady, core.ConditionTrue, false},
		{core.NodeReady, core.ConditionFalse, true},
		{core.NodeReady, core.ConditionUnknown, true},
		{core.NodeMemoryPressure, core.ConditionFalse, false},
		{core.NodeDiskPressure, core.ConditionTrue, true},
		{core.NodePIDPressure, core.ConditionUnknown, true},
		{core.NodeNetworkUnavailable, core.ConditionTrue, true},
		{"OutOfDisk", core.ConditionTrue, true},
		{"Other", core.ConditionTrue, false},
	} {
		n := &core.Node{}
		n.Name = "worker"
		n.Status.Conditions = []core.NodeCondition{{Type: tt.condition, Status: tt.status}}
		got, delay := nodeHealth(n, now)
		if (got != "") != tt.want || delay != 0 {
			t.Errorf("%s=%s: %q, %v", tt.condition, tt.status, got, delay)
		}
	}
}

func TestContainerFailures(t *testing.T) {
	for _, tt := range []struct {
		name, reason string
		init         bool
	}{
		{"app", "CrashLoopBackOff", false},
		{"setup", "ImagePullBackOff", true},
	} {
		p := oldPod(core.PodRunning)
		wait := &core.ContainerStateWaiting{Reason: tt.reason}
		status := []core.ContainerStatus{{Name: tt.name, State: core.ContainerState{
			Waiting: wait,
		}}}
		if tt.init {
			p.Status.InitContainerStatuses = status
		} else {
			p.Status.ContainerStatuses = status
		}
		if msg, _ := podHealth(p, now); msg != tt.name+": "+tt.reason {
			t.Errorf("%s: %q", tt.name, msg)
		}
	}
	p := oldPod(core.PodFailed)
	p.Status.ContainerStatuses = []core.ContainerStatus{{
		Name: "app",
		State: core.ContainerState{Terminated: &core.ContainerStateTerminated{
			ExitCode: 137, Reason: "OOMKilled",
		}},
	}}
	msg, _ := podHealth(p, now)
	if !strings.Contains(msg, "137") || !strings.Contains(msg, "OOMKilled") {
		t.Fatal(msg)
	}
}

func TestRecentRestartsExpire(t *testing.T) {
	p := oldPod(core.PodRunning)
	container := func(name string, age time.Duration, count int32) core.ContainerStatus {
		start := meta.NewTime(now.Add(-age))
		return core.ContainerStatus{
			Name: name, RestartCount: count,
			State: core.ContainerState{Running: &core.ContainerStateRunning{
				StartedAt: start,
			}},
		}
	}
	p.Status.ContainerStatuses = []core.ContainerStatus{
		container("fresh", time.Minute, 0), container("latest", 3*time.Minute, 1),
		container("earlier", 5*time.Minute, 2),
	}
	msg, delay := podHealth(p, now)
	if !strings.Contains(msg, "latest restarted") || delay != 12*time.Minute {
		t.Fatalf("unexpected restart alert: %q, %v", msg, delay)
	}
	if msg, delay := podHealth(p, now.Add(12*time.Minute)); msg != "" || delay != 0 {
		t.Fatalf("expired restart: %q, %v", msg, delay)
	}
}

func TestControlPlaneReadiness(t *testing.T) {
	p := oldPod(core.PodRunning)
	p.Status.Conditions = []core.PodCondition{
		{Type: core.PodScheduled, Status: core.ConditionTrue},
		{Type: core.PodReady, Status: core.ConditionFalse, Reason: "ContainersNotReady"},
	}
	for _, tt := range []struct {
		namespace, component string
		alert                bool
	}{
		{"kube-system", "etcd", true}, {"kube-system", "kube-scheduler", true},
		{"kube-system", "kube-controller-manager", true},
		{"default", "kube-apiserver", false}, {"kube-system", "app", false},
	} {
		p.Namespace, p.Labels = tt.namespace, map[string]string{"component": tt.component}
		msg, _ := podHealth(p, now)
		if strings.Contains(msg, "ContainersNotReady") != tt.alert {
			t.Errorf("%s/%s: %q", tt.namespace, tt.component, msg)
		}
	}
}

func TestTerminalAndDeletingObjects(t *testing.T) {
	p := oldPod(core.PodUnknown)
	p.Status.Reason = "NodeLost"
	if msg, _ := podHealth(p, now); !strings.Contains(msg, "NodeLost") {
		t.Fatal(msg)
	}
	p.Status.Phase = core.PodSucceeded
	if msg, _ := podHealth(p, now); msg != "" {
		t.Fatalf("completed Pod: %q", msg)
	}
	p.Status.Phase, p.DeletionTimestamp = core.PodFailed, new(meta.NewTime(now))
	if msg, _ := podHealth(p, now); msg != "" {
		t.Fatalf("terminating Pod: %q", msg)
	}
	n := &core.Node{ObjectMeta: p.ObjectMeta}
	n.Status.Conditions = []core.NodeCondition{{
		Type: core.NodeReady, Status: core.ConditionFalse,
	}}
	if msg, _ := nodeHealth(n, now); msg != "" {
		t.Fatalf("terminating Node: %q", msg)
	}
}
