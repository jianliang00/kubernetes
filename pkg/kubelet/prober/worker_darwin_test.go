/*
Copyright 2015 The Kubernetes Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package prober

import (
	"context"
	"testing"

	v1 "k8s.io/api/core/v1"
	"k8s.io/client-go/tools/record"
	"k8s.io/kubernetes/pkg/kubelet/prober/results"
	"k8s.io/kubernetes/pkg/probe"
	"k8s.io/utils/exec"
)

func TestTerminatingExecReadiness(t *testing.T) {
	m := newTestManager()
	w := newTestWorker(m, readiness, v1.Probe{SuccessThreshold: 1, FailureThreshold: 3})
	key := probeKey{w.pod.UID, w.container.Name, readiness}
	m.workers[key] = w
	m.statusManager.SetPodStatus(w.pod, getTestRunningStatus())
	m.prober.exec = fakeExecProber{probe.Success, nil}
	expectContinue(t, w, w.doProbe(w.execContext), "running")
	expectResult(t, w, results.Success, "running")
	m.StopLivenessAndStartup(w.pod)
	m.StopLivenessAndStartup(w.pod)
	if w.execContext.Err() == nil || len(w.manualTriggerCh) != 1 {
		t.Fatal("expected cancellation and immediate readiness update")
	}
	m.prober.exec = nil
	expectContinue(t, w, w.doProbe(w.execContext), "terminating")
	expectResult(t, w, results.Failure, "terminating")
	status := getTestRunningStatus()
	m.UpdatePodStatus(w.pod.UID, &status)
	if status.ContainerStatuses[0].Ready {
		t.Fatal("terminating exec target retained readiness")
	}
}

type cancelDuringExec struct {
	cancel context.CancelFunc
	calls  int
}

func (p *cancelDuringExec) Probe(exec.Cmd) (probe.Result, string, error) {
	p.calls++
	p.cancel()
	return probe.Unknown, "", context.Canceled
}

func TestCancelInFlightExecReadiness(t *testing.T) {
	m := newTestManager()
	w := newTestWorker(m, readiness, v1.Probe{})
	m.statusManager.SetPodStatus(w.pod, getTestRunningStatus())
	rec := record.NewFakeRecorder(5)
	m.prober.recorder = rec
	p := &cancelDuringExec{cancel: w.cancelExec}
	m.prober.exec = p
	expectContinue(t, w, w.doProbe(w.execContext), "during termination")
	if p.calls != 1 || len(rec.Events) != 0 {
		t.Fatalf("canceled check made %d calls and emitted %d events", p.calls, len(rec.Events))
	}
}

func TestTerminationKeepsNetworkReadiness(t *testing.T) {
	m := newTestManager()
	pod := getTestPod()
	c := &pod.Spec.Containers[0]
	c.ReadinessProbe = &v1.Probe{ProbeHandler: v1.ProbeHandler{HTTPGet: &v1.HTTPGetAction{}}}
	w := newWorker(m, readiness, pod, *c)
	m.workers[probeKey{pod.UID, c.Name, readiness}] = w
	m.StopLivenessAndStartup(pod)
	if w.cancelExec != nil || len(w.manualTriggerCh) != 0 || len(w.stopCh) != 0 {
		t.Fatal("HTTP readiness changed during termination")
	}
}
