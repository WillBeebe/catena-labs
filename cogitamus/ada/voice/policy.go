// Package voice implements Ada Track D Waves 1-2:
//   - D1 ("Carry a thought across clauses"): 64 browser voice specialists across
//     8 groups, deterministic parametric 16 kHz PCM16 synthesis, loudness matching,
//     and clause-join prosody continuity comparison (reset vs persistent vs lookahead).
//   - D2 ("Measure Fari precision"): 8-axis per-phone control quantization across
//     64 / 1000 / 100000 / 1000000 levels and mixed-width encoding vs the frozen
//     million.Word (1,000,000 x 8, 20 bytes/word) baseline with version/scale headers.
package voice

import (
	"fmt"

	"github.com/WillBeebe/catena-labs/cogitamus/ada/voice/internal/voicepolicy"
)

//go:generate sh -c "mkdir -p internal/voicepolicy && GOWORK=off go run -mod=readonly github.com/WillBeebe/fari/wire/cmd/faric app -experimental-app -profile go -target go_lib -package voicepolicy -o - policy.fari > internal/voicepolicy/policy_gen.go"

const (
	maxPolicyCount       = 1_000_000_000
	maxPolicyBasisPoints = 10_000
	maxPolicyMilliHz     = 1_000_000
	maxPolicyCentiDB     = 10_000
	maxPolicyMillis      = 60_000

	// MaxFirstBufferCostMS is the SWARM.md D1 ceiling on median first-buffer latency cost.
	MaxFirstBufferCostMS = 50

	// MinD2ByteSavingsBPS is the SWARM.md D2 floor on serialized byte savings (20.00%).
	MinD2ByteSavingsBPS = 2000

	// MinRequiredListeners is the SWARM.md minimum blind human listener count (3).
	MinRequiredListeners = 3
)

func approved(ok bool, err error) bool { return err == nil && ok }

// unwrapPolicyResult maps a Fari 5 Result<Bool, RangeError> (and any runtime
// trap error) into Go's checked (decision, error) convention, preserving the
// distinction between in-range Ok(false) (false, nil) and out-of-range Err
// (false, non-nil error). Public boolean wrappers normalize both via approved().
func unwrapPolicyResult(res voicepolicy.F5Result[bool, voicepolicy.RangeError], trapErr error) (bool, error) {
	if trapErr != nil {
		return false, trapErr
	}
	if !res.Ok {
		return false, fmt.Errorf("voicepolicy range error: %s", res.Err.Tag)
	}
	return res.Val, nil
}

// PolicySourceSHA256 returns the exact SHA-256 digest of the compiled policy.fari source.
func PolicySourceSHA256() string {
	return voicepolicy.FariSourceDigest
}

// evalAcceptProsodyJoin evaluates the Fari 5 accept_prosody_join policy while
// preserving checked range/sign validation errors separately from Ok(false).
func evalAcceptProsodyJoin(
	f0JumpMilliHz, maxF0JumpMilliHz int,
	energyJumpCentiDB, maxEnergyJumpCentiDB int,
	firstBufferCostMS, maxFirstBufferMS int,
	clippedSamples, criticalWordErrors int,
) (bool, error) {
	if f0JumpMilliHz < 0 || maxF0JumpMilliHz < 0 ||
		energyJumpCentiDB < 0 || maxEnergyJumpCentiDB < 0 ||
		firstBufferCostMS < 0 || maxFirstBufferMS < 0 ||
		clippedSamples < 0 || criticalWordErrors < 0 {
		return false, fmt.Errorf("voicepolicy negative input outside unsigned domain")
	}
	return unwrapPolicyResult(voicepolicy.TryAcceptProsodyJoin(
		uint64(f0JumpMilliHz),
		uint64(maxF0JumpMilliHz),
		uint64(energyJumpCentiDB),
		uint64(maxEnergyJumpCentiDB),
		uint64(firstBufferCostMS),
		uint64(maxFirstBufferMS),
		uint64(clippedSamples),
		uint64(criticalWordErrors),
	))
}

// AcceptProsodyJoin evaluates the Fari 5 D1 join-continuity guard. Negative or
// out-of-range metrics fail closed.
func AcceptProsodyJoin(
	f0JumpMilliHz, maxF0JumpMilliHz int,
	energyJumpCentiDB, maxEnergyJumpCentiDB int,
	firstBufferCostMS, maxFirstBufferMS int,
	clippedSamples, criticalWordErrors int,
) bool {
	return approved(evalAcceptProsodyJoin(
		f0JumpMilliHz, maxF0JumpMilliHz,
		energyJumpCentiDB, maxEnergyJumpCentiDB,
		firstBufferCostMS, maxFirstBufferMS,
		clippedSamples, criticalWordErrors,
	))
}

// evalAcceptD1Advancement evaluates the Fari 5 accept_d1_advancement policy while
// preserving checked range/sign validation errors separately from Ok(false).
func evalAcceptD1Advancement(
	listenerCount, majorityPreferences, totalUtterances int,
	criticalWordErrors, clippedSamples, medianFirstBufferCostMS int,
) (bool, error) {
	if listenerCount < 0 || majorityPreferences < 0 || totalUtterances < 0 ||
		criticalWordErrors < 0 || clippedSamples < 0 || medianFirstBufferCostMS < 0 {
		return false, fmt.Errorf("voicepolicy negative input outside unsigned domain")
	}
	return unwrapPolicyResult(voicepolicy.TryAcceptD1Advancement(
		uint64(listenerCount),
		uint64(majorityPreferences),
		uint64(totalUtterances),
		uint64(criticalWordErrors),
		uint64(clippedSamples),
		uint64(medianFirstBufferCostMS),
	))
}

// AcceptD1Advancement evaluates the Fari 5 D1 full advancement gate.
// Returns false whenever listenerCount < 3.
func AcceptD1Advancement(
	listenerCount, majorityPreferences, totalUtterances int,
	criticalWordErrors, clippedSamples, medianFirstBufferCostMS int,
) bool {
	return approved(evalAcceptD1Advancement(
		listenerCount, majorityPreferences, totalUtterances,
		criticalWordErrors, clippedSamples, medianFirstBufferCostMS,
	))
}

// evalAcceptPrecisionReduction evaluates the Fari 5 accept_precision_reduction
// policy while preserving checked range/sign errors separately from Ok(false).
func evalAcceptPrecisionReduction(
	byteSavingsBPS int,
	rangeErrors, decodeErrors, wordErrors int,
	listenerCount, majorityLosses, maxMajorityLosses int,
) (bool, error) {
	if byteSavingsBPS < 0 || rangeErrors < 0 || decodeErrors < 0 || wordErrors < 0 ||
		listenerCount < 0 || majorityLosses < 0 || maxMajorityLosses < 0 {
		return false, fmt.Errorf("voicepolicy negative input outside unsigned domain")
	}
	return unwrapPolicyResult(voicepolicy.TryAcceptPrecisionReduction(
		uint64(byteSavingsBPS),
		uint64(rangeErrors),
		uint64(decodeErrors),
		uint64(wordErrors),
		uint64(listenerCount),
		uint64(majorityLosses),
		uint64(maxMajorityLosses),
	))
}

// AcceptPrecisionReduction evaluates the Fari 5 D2 quantization safety and
// advancement gate. Returns false (pending) whenever listenerCount < 3.
func AcceptPrecisionReduction(
	byteSavingsBPS int,
	rangeErrors, decodeErrors, wordErrors int,
	listenerCount, majorityLosses, maxMajorityLosses int,
) bool {
	return approved(evalAcceptPrecisionReduction(
		byteSavingsBPS, rangeErrors, decodeErrors, wordErrors,
		listenerCount, majorityLosses, maxMajorityLosses,
	))
}

// evalOfflinePrecisionReady evaluates the Fari 5 offline_precision_ready policy
// while preserving checked range/sign errors separately from Ok(false).
func evalOfflinePrecisionReady(byteSavingsBPS, rangeErrors, decodeErrors, wordErrors int) (bool, error) {
	if byteSavingsBPS < 0 || rangeErrors < 0 || decodeErrors < 0 || wordErrors < 0 {
		return false, fmt.Errorf("voicepolicy negative input outside unsigned domain")
	}
	return unwrapPolicyResult(voicepolicy.TryOfflinePrecisionReady(
		uint64(byteSavingsBPS),
		uint64(rangeErrors),
		uint64(decodeErrors),
		uint64(wordErrors),
	))
}

// OfflinePrecisionReady evaluates the Fari 5 D2 offline readiness check
// (>= 20% byte savings, zero range/decode/word errors).
func OfflinePrecisionReady(byteSavingsBPS, rangeErrors, decodeErrors, wordErrors int) bool {
	return approved(evalOfflinePrecisionReady(byteSavingsBPS, rangeErrors, decodeErrors, wordErrors))
}

// Pure Go reference implementations retained for Go-vs-Fari corpus equivalence tests.
func acceptProsodyJoinRef(
	f0JumpMilliHz, maxF0JumpMilliHz int,
	energyJumpCentiDB, maxEnergyJumpCentiDB int,
	firstBufferCostMS, maxFirstBufferMS int,
	clippedSamples, criticalWordErrors int,
) bool {
	if f0JumpMilliHz < 0 || maxF0JumpMilliHz < 0 ||
		f0JumpMilliHz > maxPolicyMilliHz || maxF0JumpMilliHz > maxPolicyMilliHz ||
		energyJumpCentiDB < 0 || maxEnergyJumpCentiDB < 0 ||
		energyJumpCentiDB > maxPolicyCentiDB || maxEnergyJumpCentiDB > maxPolicyCentiDB ||
		firstBufferCostMS < 0 || maxFirstBufferMS < 0 ||
		firstBufferCostMS > maxPolicyMillis || maxFirstBufferMS > maxPolicyMillis ||
		clippedSamples < 0 || criticalWordErrors < 0 ||
		clippedSamples > maxPolicyCount || criticalWordErrors > maxPolicyCount {
		return false
	}
	return f0JumpMilliHz <= maxF0JumpMilliHz &&
		energyJumpCentiDB <= maxEnergyJumpCentiDB &&
		firstBufferCostMS <= maxFirstBufferMS &&
		maxFirstBufferMS <= MaxFirstBufferCostMS &&
		clippedSamples == 0 &&
		criticalWordErrors == 0
}

func acceptD1AdvancementRef(
	listenerCount, majorityPreferences, totalUtterances int,
	criticalWordErrors, clippedSamples, medianFirstBufferCostMS int,
) bool {
	if listenerCount < 0 || majorityPreferences < 0 || totalUtterances < 0 ||
		criticalWordErrors < 0 || clippedSamples < 0 || medianFirstBufferCostMS < 0 ||
		listenerCount > maxPolicyCount || majorityPreferences > maxPolicyCount ||
		totalUtterances > maxPolicyCount || criticalWordErrors > maxPolicyCount ||
		clippedSamples > maxPolicyCount || medianFirstBufferCostMS > maxPolicyMillis {
		return false
	}
	return listenerCount >= MinRequiredListeners &&
		totalUtterances >= 24 &&
		majorityPreferences >= 16 &&
		criticalWordErrors == 0 &&
		clippedSamples == 0 &&
		medianFirstBufferCostMS <= MaxFirstBufferCostMS
}

func acceptPrecisionReductionRef(
	byteSavingsBPS int,
	rangeErrors, decodeErrors, wordErrors int,
	listenerCount, majorityLosses, maxMajorityLosses int,
) bool {
	if byteSavingsBPS < 0 || byteSavingsBPS > maxPolicyBasisPoints ||
		rangeErrors < 0 || decodeErrors < 0 || wordErrors < 0 ||
		listenerCount < 0 || majorityLosses < 0 || maxMajorityLosses < 0 ||
		rangeErrors > maxPolicyCount || decodeErrors > maxPolicyCount ||
		wordErrors > maxPolicyCount || listenerCount > maxPolicyCount ||
		majorityLosses > maxPolicyCount || maxMajorityLosses > maxPolicyCount {
		return false
	}
	return byteSavingsBPS >= MinD2ByteSavingsBPS &&
		rangeErrors == 0 &&
		decodeErrors == 0 &&
		wordErrors == 0 &&
		listenerCount >= MinRequiredListeners &&
		maxMajorityLosses <= 2 &&
		majorityLosses <= maxMajorityLosses
}

func offlinePrecisionReadyRef(byteSavingsBPS, rangeErrors, decodeErrors, wordErrors int) bool {
	if byteSavingsBPS < 0 || byteSavingsBPS > maxPolicyBasisPoints ||
		rangeErrors < 0 || decodeErrors < 0 || wordErrors < 0 ||
		rangeErrors > maxPolicyCount || decodeErrors > maxPolicyCount || wordErrors > maxPolicyCount {
		return false
	}
	return byteSavingsBPS >= MinD2ByteSavingsBPS &&
		rangeErrors == 0 &&
		decodeErrors == 0 &&
		wordErrors == 0
}
