package monitor

import (
	"fmt"
	"time"

	core "k8s.io/api/core/v1"
)

const podGrace = 15 * time.Minute

// A positive delay schedules another observation even if Kubernetes sends no update.
func podHealth(p *core.Pod, now time.Time) (string, time.Duration) {
	if !p.DeletionTimestamp.IsZero() || p.Status.Phase == core.PodSucceeded {
		return "", 0
	}
	if delay := p.CreationTimestamp.Add(podGrace).Sub(now); delay > 0 {
		return "", delay
	}

	var restart string
	var latest time.Time
	for _, group := range [][]core.ContainerStatus{
		p.Status.InitContainerStatuses, p.Status.ContainerStatuses,
	} {
		for _, c := range group {
			if wait := c.State.Waiting; wait != nil && wait.Reason != "" {
				return c.Name + ": " + wait.Reason, 0
			}
			if exit := c.State.Terminated; exit != nil && exit.ExitCode != 0 {
				return fmt.Sprintf("%s exited with code %d (%s)",
					c.Name, exit.ExitCode, exit.Reason), 0
			}
			if run := c.State.Running; run != nil && c.RestartCount > 0 &&
				run.StartedAt.After(latest) {
				latest = run.StartedAt.Time
				restart = fmt.Sprintf("%s restarted at %s (restart count %d)",
					c.Name, latest.UTC().Format(time.RFC3339), c.RestartCount)
			}
		}
	}
	for _, c := range p.Status.Conditions {
		if c.Status == core.ConditionTrue {
			continue
		}
		if c.Type == core.PodScheduled || (c.Type == core.PodReady && controlPlanePod(p)) {
			return condition(string(c.Type), c.Reason, c.Message), 0
		}
	}
	switch p.Status.Phase {
	case core.PodFailed, core.PodUnknown, core.PodPending:
		return condition(string(p.Status.Phase), p.Status.Reason, p.Status.Message), 0
	}
	if delay := latest.Add(podGrace).Sub(now); delay > 0 {
		return restart, delay
	}
	return "", 0
}

func controlPlanePod(p *core.Pod) bool {
	switch p.Labels["component"] {
	case "kube-apiserver", "kube-scheduler", "kube-controller-manager", "etcd":
		return p.Namespace == "kube-system"
	}
	return false
}

func nodeHealth(n *core.Node, _ time.Time) (string, time.Duration) {
	if !n.DeletionTimestamp.IsZero() {
		return "", 0
	}
	for _, c := range n.Status.Conditions {
		switch c.Type {
		case core.NodeReady:
			if c.Status == core.ConditionTrue {
				continue
			}
		case core.NodeMemoryPressure, core.NodeDiskPressure, core.NodePIDPressure,
			core.NodeNetworkUnavailable, "OutOfDisk":
			if c.Status == core.ConditionFalse {
				continue
			}
		default:
			continue
		}
		state := fmt.Sprintf("%s=%s", c.Type, c.Status)
		return condition(state, c.Reason, c.Message), 0
	}
	return "", 0
}

func condition(state, reason, message string) string {
	if reason != "" {
		state += ": " + reason
	}
	if message != "" {
		state += ": " + message
	}
	return state
}
