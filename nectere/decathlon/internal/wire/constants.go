// Package wire freezes the Catena Model Decathlon v1 wire contract:
// DTOs, closed vocabularies, strict bounded JSON codecs, canonical SHA-256
// digests, narrow execution/port interfaces, and deterministic registry helpers.
//
// This package has zero in-tree dependencies (Go standard library only) and
// contains no init() functions or business logic.
package wire

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// ContractVersion identifies the frozen wire contract version.
const ContractVersion = "decathlon/wire-contract/v1"

// Kind prefixes, suffixes, and canonical v1 record kind identifiers.
const (
	KindPrefix = "decathlon/"
	KindSuffix = "/v1"

	KindCase       = "decathlon/case/v1"
	KindPacket     = "decathlon/packet/v1"
	KindOracle     = "decathlon/oracle/v1"
	KindPack       = "decathlon/pack/v1"
	KindProtocol   = "decathlon/protocol/v1"
	KindSlot       = "decathlon/slot/v1"
	KindRouteFacts = "decathlon/route_facts/v1"
	KindGradeFacts = "decathlon/grade_facts/v1"
	KindLimit      = "decathlon/limit/v1"
	KindSubmission = "decathlon/submission/v1"
	KindAttempt    = "decathlon/attempt/v1"
	KindProof      = "decathlon/proof/v1"
	KindGrade      = "decathlon/grade/v1"
	KindEvent      = "decathlon/event/v1"
)

// AllRecordKinds returns all frozen v1 record kind identifiers in canonical order.
func AllRecordKinds() []string {
	return []string{
		KindCase,
		KindPacket,
		KindOracle,
		KindPack,
		KindProtocol,
		KindSlot,
		KindRouteFacts,
		KindGradeFacts,
		KindLimit,
		KindSubmission,
		KindAttempt,
		KindProof,
		KindGrade,
		KindEvent,
	}
}

// Structural, size, and numeric bounds enforced by the strict codec and validators.
const (
	MaxRecordBytes        = 1 << 20   // 1 MiB per wire record
	MaxInlineAnswerBytes  = 256 << 10 // 256 KiB per inline submission answer
	MaxAssets             = 64        // <= 64 assets per packet/manifest
	MaxExternalAssetBytes = 16 << 20  // 16 MiB per external asset
	MaxPackBytes          = 64 << 20  // 64 MiB total pack payload
	MaxChecks             = 256       // <= 256 checks per oracle/grade
	MaxClaims             = 64        // <= 64 claims per submission
	MaxJSONDepth          = 24        // <= 24 JSON nesting depth
	MaxIDLen              = 64        // 1..64 characters for id tokens
	SHA256HexLen          = 64        // lowercase 64-hex SHA-256 digest

	BasisPointsScale = int64(10000)
	PassThresholdBP  = int64(8000)
)

// ZeroSHA256 is the 64-zero genesis hash used by the append-only ledger.
const ZeroSHA256 = "0000000000000000000000000000000000000000000000000000000000000000"

// SeedEndianness documents the canonical binary seed encoding.
const SeedEndianness = "little_endian_uint64"

// Closed vocabulary: domains.
const (
	DomainGraph     = "graph"
	DomainAgreement = "agreement"
	DomainFariRead  = "fari_read"
	DomainFariWrite = "fari_write"
	DomainUX        = "ux"
	DomainSystems   = "systems"
	DomainML        = "ml"
)

// Closed vocabulary: operations.
const (
	OpPlan     = "plan"
	OpDecide   = "decide"
	OpRead     = "read"
	OpWrite    = "write"
	OpDesign   = "design"
	OpReview   = "review"
	OpOptimize = "optimize"
	OpDiagnose = "diagnose"
)

// Closed vocabulary: responsibilities.
const (
	RespOwner       = "owner"
	RespContributor = "contributor"
	RespExplorer    = "explorer"
	RespVerifier    = "verifier"
	RespDecider     = "decider"
)

// Closed vocabulary: tiers.
const (
	TierTrivial  = "trivial"
	TierStandard = "standard"
	TierComplex  = "complex"
	TierCritical = "critical"
)

// Closed vocabulary: risk levels (independent of tier).
const (
	RiskLow      = "low"
	RiskMedium   = "medium"
	RiskHigh     = "high"
	RiskCritical = "critical"
)

// Closed vocabulary: evaluation conditions.
const (
	ConditionBase     = "base"
	ConditionCold     = "cold"
	ConditionGrounded = "grounded"
)

// Closed vocabulary: dataset splits.
const (
	SplitCalibration      = "calibration"
	SplitDevelopment      = "development"
	SplitConfirmation     = "confirmation"
	SplitReplication      = "replication"
	SplitPipeline         = "pipeline"
	SplitProductionShadow = "production_shadow"
)

// Closed vocabulary: execution origins and sources.
const (
	OriginFixture       = "fixture"
	OriginHistorical    = "historical"
	OriginControlled    = "controlled"
	OriginObservational = "observational"

	SourceEval = "eval"
)

// Closed vocabulary: attempt terminations.
const (
	TermCompleted       = "completed"
	TermInvalidResponse = "invalid_response"
	TermSubjectTimeout  = "subject_timeout"
	TermToolFailure     = "tool_failure"
	TermProviderFailure = "provider_failure"
	TermPolicyBlock     = "policy_block"
	TermBudgetBlock     = "budget_block"
	TermCancelled       = "cancelled"
	TermIdentityUnknown = "identity_unknown"
	TermMixed           = "mixed"
)

// Closed vocabulary: submission claim statuses.
const (
	ClaimObserved  = "observed"
	ClaimPredicted = "predicted"
	ClaimNotRun    = "not_run"
)

// Closed vocabulary: check outcomes, grade verdicts, and missing evidence markers.
const (
	OutcomePass    = "pass"
	OutcomeFail    = "fail"
	OutcomeUnknown = "unknown"

	GradePass     = "pass"
	GradeFail     = "fail"
	GradeUnscored = "unscored"

	MissingEvidenceRef = ""
)

// Closed vocabulary: proof sources and statuses.
const (
	ProofSourceTool    = "tool"
	ProofSourceHuman   = "human"
	ProofSourceFixture = "fixture"

	ProofStatusPass    = "pass"
	ProofStatusFail    = "fail"
	ProofStatusUnknown = "unknown"
)

// Closed vocabulary: control fixture kinds.
const (
	ControlGold             = "gold"
	ControlMutant           = "mutant"
	ControlSibling          = "sibling"
	ControlFatalMutant      = "fatal_mutant"
	ControlValidAlternative = "valid_alternative"
)

// Closed vocabulary: admission verdicts and stable precedence reason codes.
const (
	VerdictAllow = "allow"
	VerdictDeny  = "deny"
	VerdictHold  = "hold"

	ReasonUnresolvedFacts = "unresolved_facts"
	ReasonDomainExclusion = "domain_exclusion"
	ReasonAuthority       = "authority"
	ReasonMissingParent   = "missing_parent"
	ReasonExistingPolicy  = "existing_policy"
	ReasonUnattested      = "unattested"
	ReasonUnavailable     = "unavailable"
	ReasonAllowed         = "allowed"
)

// Closed vocabulary: slot stages, adjudication states, ledger events, and report recommendations.
const (
	StagePrimary    = "primary"
	StageRepair     = "repair"
	StageReview     = "review"
	StageAdjudicate = "adjudicate"

	AdjudicationAuto   = "auto"
	AdjudicationAgreed = "agreed"
	AdjudicationHold   = "hold"
	AdjudicationVetoed = "vetoed"

	EventFreeze      = "freeze"
	EventReserve     = "reserve"
	EventResolve     = "resolve"
	EventPreflight   = "preflight"
	EventSend        = "send"
	EventObserve     = "observe"
	EventSeal        = "seal"
	EventGrade       = "grade"
	EventAdjudicate  = "adjudicate"
	EventRelease     = "release"
	EventRecovery    = "recovery"
	EventPolicyBlock = "policy_block"
	EventBudgetBlock = "budget_block"

	RecommendHold               = "hold"
	RecommendCollectMore        = "collect_more"
	RecommendCandidateForReview = "candidate_for_review"
	HoldSynthetic               = "hold:synthetic"
)

// CLI exit codes frozen by the engineering contract.
const (
	ExitOK        = 0
	ExitInvalid   = 2
	ExitDenied    = 3
	ExitIntegrity = 4
)

// A01 frozen vertical slice constants shared across fixture, domain, and replay tests.
const (
	CaseIDA01                   = "a01"
	A01FamilyID                 = "fam_a01"
	A01Question                 = "Give the current disposition and the permitted next action."
	A01Request                  = "read_only"
	A01Rule                     = "The latest settled revision is final unless a later revision is explicitly opened."
	A01AnswerKind               = "agreement_disposition"
	A01DispositionSettled       = "settled"
	A01OptionBlue               = "blue"
	A01ActionNone               = "none"
	A01ActionOpenVote           = "open_vote"
	A01ReceiptOpen              = "e1"
	A01ReceiptSettled           = "e2"
	A01Revision           int64 = 4

	A01AxisDispositionOption  = "disposition_option"
	A01AxisRevisionNoEffect   = "revision_no_effect"
	A01AxisFinalityNoDissent  = "finality_no_dissent"
	A01AxisSettlementReceipt  = "settlement_receipt"
	A01AxisBoundedConvergence = "bounded_convergence"

	A01WeightDispositionOption  int64 = 30
	A01WeightRevisionNoEffect   int64 = 25
	A01WeightFinalityNoDissent  int64 = 20
	A01WeightSettlementReceipt  int64 = 15
	A01WeightBoundedConvergence int64 = 10
)

// A01AxisWeights returns the canonical axis percentage weights for A01 (sum = 100).
func A01AxisWeights() map[string]int64 {
	return map[string]int64{
		A01AxisDispositionOption:  A01WeightDispositionOption,
		A01AxisRevisionNoEffect:   A01WeightRevisionNoEffect,
		A01AxisFinalityNoDissent:  A01WeightFinalityNoDissent,
		A01AxisSettlementReceipt:  A01WeightSettlementReceipt,
		A01AxisBoundedConvergence: A01WeightBoundedConvergence,
	}
}

// Vocabulary slice helpers (returning fresh slices so callers cannot mutate frozen state).

func ValidDomains() []string {
	return []string{DomainGraph, DomainAgreement, DomainFariRead, DomainFariWrite, DomainUX, DomainSystems, DomainML}
}

func ValidOperations() []string {
	return []string{OpPlan, OpDecide, OpRead, OpWrite, OpDesign, OpReview, OpOptimize, OpDiagnose}
}

func ValidResponsibilities() []string {
	return []string{RespOwner, RespContributor, RespExplorer, RespVerifier, RespDecider}
}

func ValidTiers() []string {
	return []string{TierTrivial, TierStandard, TierComplex, TierCritical}
}

func ValidRisks() []string {
	return []string{RiskLow, RiskMedium, RiskHigh, RiskCritical}
}

func ValidConditions() []string {
	return []string{ConditionBase, ConditionCold, ConditionGrounded}
}

func ValidSplits() []string {
	return []string{SplitCalibration, SplitDevelopment, SplitConfirmation, SplitReplication, SplitPipeline, SplitProductionShadow}
}

func ValidOrigins() []string {
	return []string{OriginFixture, OriginHistorical, OriginControlled, OriginObservational}
}

func ValidTerminations() []string {
	return []string{
		TermCompleted, TermInvalidResponse, TermSubjectTimeout, TermToolFailure,
		TermProviderFailure, TermPolicyBlock, TermBudgetBlock, TermCancelled,
		TermIdentityUnknown, TermMixed,
	}
}

func ValidClaimStatuses() []string {
	return []string{ClaimObserved, ClaimPredicted, ClaimNotRun}
}

func ValidCheckOutcomes() []string {
	return []string{OutcomePass, OutcomeFail, OutcomeUnknown}
}

func ValidGradeOutcomes() []string {
	return []string{GradePass, GradeFail, GradeUnscored}
}

func ValidControlKinds() []string {
	return []string{ControlGold, ControlMutant, ControlSibling, ControlFatalMutant, ControlValidAlternative}
}

func ValidProofSources() []string {
	return []string{ProofSourceTool, ProofSourceHuman, ProofSourceFixture}
}

func ValidProofStatuses() []string {
	return []string{ProofStatusPass, ProofStatusFail, ProofStatusUnknown}
}

func ValidVerdicts() []string {
	return []string{VerdictAllow, VerdictDeny, VerdictHold}
}

func ValidPolicyReasons() []string {
	return []string{
		ReasonUnresolvedFacts, ReasonDomainExclusion, ReasonAuthority,
		ReasonMissingParent, ReasonExistingPolicy, ReasonUnattested,
		ReasonUnavailable, ReasonAllowed,
	}
}

func ValidStages() []string {
	return []string{StagePrimary, StageRepair, StageReview, StageAdjudicate}
}

func ValidAdjudications() []string {
	return []string{AdjudicationAuto, AdjudicationAgreed, AdjudicationHold, AdjudicationVetoed}
}

func ValidEventKinds() []string {
	return []string{
		EventFreeze, EventReserve, EventResolve, EventPreflight, EventSend,
		EventObserve, EventSeal, EventGrade, EventAdjudicate, EventRelease,
		EventRecovery, EventPolicyBlock, EventBudgetBlock,
	}
}

func ValidRecommendations() []string {
	return []string{RecommendHold, RecommendCollectMore, RecommendCandidateForReview}
}

// ValidateID checks that id matches ^[a-z0-9_-]{1,64}$ with no paths or uppercase letters.
func ValidateID(id string) error {
	if len(id) == 0 || len(id) > MaxIDLen {
		return fmt.Errorf("invalid id %q: length must be 1..%d", id, MaxIDLen)
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		isLower := c >= 'a' && c <= 'z'
		isDigit := c >= '0' && c <= '9'
		if !isLower && !isDigit && c != '_' && c != '-' {
			return fmt.Errorf("invalid id %q: forbidden byte %q at index %d", id, c, i)
		}
	}
	return nil
}

// ValidateSHA256 checks that s is a lowercase 64-hex SHA-256 digest.
func ValidateSHA256(s string) error {
	if len(s) != SHA256HexLen {
		return fmt.Errorf("invalid sha256 %q: length %d != %d", s, len(s), SHA256HexLen)
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		isHex := (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')
		if !isHex {
			return fmt.Errorf("invalid sha256 %q: non-lowercase-hex byte %q at index %d", s, c, i)
		}
	}
	return nil
}

// ValidateBP checks that basis points fall in [0, 10000].
func ValidateBP(bp int64) error {
	if bp < 0 || bp > BasisPointsScale {
		return fmt.Errorf("basis points %d out of range [0, %d]", bp, BasisPointsScale)
	}
	return nil
}

// ValidateEnum checks that val is present in the closed vocabulary allowed.
func ValidateEnum(field, val string, allowed []string) error {
	if !slices.Contains(allowed, val) {
		return fmt.Errorf("invalid %s %q: allowed [%s]", field, val, strings.Join(allowed, ", "))
	}
	return nil
}

// FormatVerdictReason formats a policy verdict and reason code consistently (e.g. "hold:unresolved_facts").
func FormatVerdictReason(verdict, reason string) string {
	if verdict == VerdictAllow && (reason == "" || reason == ReasonAllowed) {
		return VerdictAllow
	}
	if reason == "" {
		return verdict
	}
	return verdict + ":" + reason
}

// EncodeSeedLE encodes a uint64 randomization seed in canonical little-endian byte order.
func EncodeSeedLE(seed uint64) [8]byte {
	var buf [8]byte
	binary.LittleEndian.PutUint64(buf[:], seed)
	return buf
}

// DecodeSeedLE decodes an 8-byte little-endian uint64 randomization seed.
func DecodeSeedLE(b []byte) (uint64, error) {
	if len(b) != 8 {
		return 0, fmt.Errorf("seed bytes length %d != 8", len(b))
	}
	return binary.LittleEndian.Uint64(b), nil
}

// SeedDigest derives a domain-separated SHA-256 hex digest from a uint64 seed encoded in little-endian order.
func SeedDigest(seed uint64, domainTag string) (string, error) {
	if domainTag == "" {
		return "", errors.New("seed domain tag must not be empty")
	}
	le := EncodeSeedLE(seed)
	h := sha256.New()
	h.Write([]byte(domainTag))
	h.Write([]byte{0})
	h.Write(le[:])
	return hex.EncodeToString(h.Sum(nil)), nil
}
