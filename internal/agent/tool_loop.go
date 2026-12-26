package agent

import (
	"crypto/sha256"
	"encoding/json"

	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
)

// Keep only digests, local to this execution. A long run visiting new pages
// must not retain arguments, tool output or screenshots in the detector.
const recentToolCalls = 64

type toolObservation struct {
	call   [sha256.Size]byte
	result [sha256.Size]byte // zero for a failed call, regardless of its error text
}

type toolLoopGuard struct {
	recent []toolObservation

	lastRound [sha256.Size]byte
	identical int // includes the first occurrence of this ordered batch
	repeated  int // consecutive batches in which every call repeated an earlier observation
	notified  bool
}

// Compare successful polls to their latest success, even across intermittent
// failures. The first failure and the first success are both new evidence.
// A successful poll that changes back to an older value is also new.
func (g *toolLoopGuard) unchanged(obs toolObservation) bool {
	for i := len(g.recent) - 1; i >= 0; i-- {
		prev := g.recent[i]
		if prev.call == obs.call {
			return prev.result == obs.result
		}
	}
	return false
}

// The assistant message already has canonical JSON arguments. Use the rendered
// tool replies so structured evidence counts, but private telemetry does not.
// Call IDs, free-form assistant text and changing failure diagnostics are noise.
func observeToolCall(name, arguments, output string, result *types.ToolResult) toolObservation {
	if result == nil || !result.Success {
		return toolObservation{call: sha256.Sum256([]byte("failure\x00" + name + "\x00" + arguments))}
	}
	obs := toolObservation{call: sha256.Sum256([]byte("success\x00" + name + "\x00" + arguments))}
	if result.ShellOutputDigest != nil {
		obs.result = *result.ShellOutputDigest
	} else {
		obs.result = sha256.Sum256([]byte(output))
	}
	if len(result.Images) == 0 && result.OutputFiles == nil {
		return obs
	}
	// Hash images separately to avoid copying base64 into another JSON payload.
	// OutputFiles distinguishes no inspection (nil) from no files found ([]).
	data, _ := json.Marshal(struct {
		Detail, Focus             string
		Descriptions, OutputFiles []string
	}{result.ImageDetail, result.ImageFocus, result.ImageDescriptions, result.OutputFiles})
	h := sha256.New()
	h.Write(obs.result[:])
	for _, image := range result.Images {
		sum := sha256.Sum256([]byte(image))
		h.Write(sum[:])
	}
	h.Write(data)
	h.Sum(obs.result[:0])
	return obs
}

// observe compares one completed batch with *prior* rounds. Six duplicates in
// one response give the model just one chance to learn from the outcome.
// messages starts with appendToolResults' assistant message and its tool replies.
func (g *toolLoopGuard) observe(
	calls []types.ToolCall, messages []chat.Message, waitingForChild bool,
) (notify bool, stop types.ToolLoopStopReason) {
	if len(calls) == 0 || len(messages) < 1+len(calls) || len(messages[0].ToolCalls) != len(calls) {
		*g = toolLoopGuard{}
		return false, ""
	}
	round := sha256.New()
	current := make([]toolObservation, 0, min(len(calls), recentToolCalls))
	allRepeated, allFailed, allPolling := true, true, true
	waits := 0
	for i, call := range calls {
		r := call.Result
		// These waits make progress outside the reply. They are left out of the
		// history and the round signature, and a batch that contains one is not
		// stopped: its other calls are still judged, but ending the turn would
		// cut the wait short. A rejected wait or a wait with no child must
		// still be bounded like any other call.
		if r != nil && (r.WaitPending || (waitingForChild && call.Name == "wait_agent" && r.Success)) {
			waits++
			continue
		}
		args := messages[0].ToolCalls[i].Function.Arguments
		obs := observeToolCall(call.Name, args, messages[i+1].Content, r)
		allRepeated = allRepeated && g.unchanged(obs)
		allFailed = allFailed && (r == nil || !r.Success)
		allPolling = allPolling && r != nil && r.Success && r.PollPending
		if len(calls)-i <= recentToolCalls {
			current = append(current, obs)
		}
		round.Write(obs.call[:])
		round.Write(obs.result[:])
	}
	if waits == len(calls) {
		// Nothing in this batch can be judged. Start over, as a lone wait
		// always did.
		*g = toolLoopGuard{}
		return false, ""
	}
	g.recent = append(g.recent, current...)
	if len(g.recent) > recentToolCalls {
		g.recent = g.recent[len(g.recent)-recentToolCalls:]
	}

	var signature [sha256.Size]byte
	round.Sum(signature[:0])
	if signature == g.lastRound {
		g.identical++
		// Even a batch larger than the history window can repeat verbatim.
		allRepeated = true
	} else {
		g.lastRound, g.identical = signature, 1
	}
	if allRepeated {
		g.repeated++
	} else {
		g.repeated, g.notified = 0, false
	}
	warn := g.identical >= repeatedToolRoundNoticeAt || g.repeated >= cyclicToolRoundNoticeAt
	exhausted := g.identical >= maxRepeatedToolRounds || g.repeated >= maxCyclicToolRounds
	if allPolling {
		warn = g.repeated >= pendingPollNoticeAt
		exhausted = g.repeated >= maxPendingPollRounds
	}
	if exhausted && waits == 0 {
		if allFailed {
			return false, types.ToolLoopRepeatedFailures
		}
		return false, types.ToolLoopNoProgress
	}
	if !g.notified && warn {
		g.notified = true
		return true, ""
	}
	return false, ""
}
