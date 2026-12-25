// Package e3 implements Ada 07 Track E Wave 3 (E3 · Protect audio deadlines):
// bounded per-lane browser scheduling, strict capture/cancel/audio-deadline priority,
// cancellable quantum-yielding planning, deferred low-value UI/eager renders under load,
// separate browser AudioWorklet and ScriptProcessor benchmarks, and a clean scheduler
// interface for E4.
package e3

import "github.com/WillBeebe/catena-labs/cogitamus/ada/runtime/e3/internal/e3policy"

//go:generate sh -c "mkdir -p internal/e3policy && GOWORK=off go run -mod=readonly github.com/WillBeebe/fari/wire/cmd/faric app -experimental-app -profile go -target go_lib -package e3policy -o - policy.fari > internal/e3policy/policy_gen.go"

const maxPolicyCount = 1_000_000_000

// TaskLane identifies a scheduling lane inside the browser runtime.
type TaskLane string

const (
	LaneIdle        TaskLane = "idle"
	LaneCapture     TaskLane = "capture"
	LaneCancel      TaskLane = "cancel"
	LaneAudioRender TaskLane = "audio_render"
	LanePlan        TaskLane = "plan"
	LaneUI          TaskLane = "ui"
)

// PolicySourceSHA256 returns the exact SHA-256 digest of the compiled policy.fari source.
func PolicySourceSHA256() string {
	return e3policy.FariSourceDigest
}

// SelectNextTask evaluates the compiled Fari 5 select_next_task pure fn.
// Strictly prioritizes capture, cancellation, and urgent audio render deadlines
// ahead of planning, and defers low-value UI/eager renders when loadHigh is true.
func SelectNextTask(captureReady, cancelReady, audioUrgent, planReady, uiReady, loadHigh bool) TaskLane {
	choice, err := e3policy.TrySelectNextTask(captureReady, cancelReady, audioUrgent, planReady, uiReady, loadHigh)
	if err != nil {
		return LaneIdle
	}
	switch choice {
	case e3policy.TaskChoice_Capture():
		return LaneCapture
	case e3policy.TaskChoice_Cancel():
		return LaneCancel
	case e3policy.TaskChoice_AudioRender():
		return LaneAudioRender
	case e3policy.TaskChoice_Plan():
		return LanePlan
	case e3policy.TaskChoice_UI():
		return LaneUI
	default:
		return LaneIdle
	}
}

// AdmitQueueItem evaluates the compiled Fari 5 admit_queue_item pure fn.
// Enforces strict bounded queue capacity (queueCap > 0 && queueDepth < queueCap)
// and disables non-capture eager speculative generation under load. Negative or
// out-of-range counts fail closed.
func AdmitQueueItem(queueDepth, queueCap int, isCapture, underLoad, isEagerRender bool) bool {
	if queueDepth < 0 || queueCap < 0 {
		return false
	}
	ok, err := e3policy.TryAdmitQueueItem(uint64(queueDepth), uint64(queueCap), isCapture, underLoad, isEagerRender)
	return err == nil && ok
}

// Pure Go reference implementations retained for exhaustive Go-vs-Fari parity tests.
func selectNextTaskRef(captureReady, cancelReady, audioUrgent, planReady, uiReady, loadHigh bool) TaskLane {
	switch {
	case captureReady:
		return LaneCapture
	case cancelReady:
		return LaneCancel
	case audioUrgent:
		return LaneAudioRender
	case planReady:
		return LanePlan
	case uiReady && !loadHigh:
		return LaneUI
	default:
		return LaneIdle
	}
}

func admitQueueItemRef(queueDepth, queueCap int, isCapture, underLoad, isEagerRender bool) bool {
	if queueDepth < 0 || queueCap < 0 || queueDepth > maxPolicyCount || queueCap > maxPolicyCount {
		return false
	}
	if queueCap <= 0 || queueDepth >= queueCap {
		return false
	}
	if !isCapture && underLoad && isEagerRender {
		return false
	}
	return true
}
