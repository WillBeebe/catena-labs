package policy_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/policy"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

type fakeTransport struct {
	sends     int
	bytesSent int
	writes    int
	approvals int
}

func (f *fakeTransport) Run(_ context.Context, pkt wire.Packet, _ wire.Limit) (wire.Execution, error) {
	f.sends++
	f.bytesSent += len(pkt.Prompt) + len(pkt.ItemKey)
	return wire.Execution{
		RawSubmission:      []byte(`{}`),
		Proofs:             []wire.Proof{},
		Termination:        wire.TermCompleted,
		Cost:               wire.CostRecord{NativeUnits: map[string]int64{}},
		ObservedModelChain: []string{"ref_a"},
	}, nil
}

func (f *fakeTransport) Write()   { f.writes++ }
func (f *fakeTransport) Approve() { f.approvals++ }

func samplePacket() wire.Packet {
	return wire.Packet{
		Kind:           wire.KindPacket,
		ItemKey:        "item_test_01",
		Prompt:         "synthetic evaluation prompt payload",
		Assets:         []wire.AssetRef{},
		AnswerKind:     "test_kind",
		Constraints:    []string{"read_only"},
		PublicExamples: []json.RawMessage{},
		Limit: wire.Limit{
			Kind:               wire.KindLimit,
			ID:                 "lim_1",
			MaxInputTokens:     1000,
			MaxOutputTokens:    500,
			MaxToolCalls:       0,
			MaxWallMS:          5000,
			MaxRepairs:         0,
			BucketReservations: map[string]int64{"fixture_tokens": 1500},
		},
	}
}

func baseRouteFacts(modelClass string) wire.RouteFacts {
	return wire.RouteFacts{
		Kind:                 wire.KindRouteFacts,
		Domains:              []string{wire.DomainAgreement},
		TouchesML:            false,
		Classified:           true,
		Operation:            wire.OpRead,
		Responsibility:       wire.RespExplorer,
		Risk:                 wire.RiskLow,
		ReadOnly:             true,
		FamilyClass:          "fam_standard",
		ModelClass:           modelClass,
		IdentityVerified:     true,
		EligibleRole:         true,
		UpstreamAccepted:     true,
		UpstreamTrusted:      true,
		UpstreamCurrent:      true,
		IndependentValidator: true,
		ConstraintsOK:        true,
		Healthy:              true,
		BudgetOK:             true,
		StrictMatch:          true,
		Phase:                "replay",
		PolicySHA:            policy.PolicySourceSHA256(),
	}
}

// independentOracle computes expected (verdict, reason) directly from the 8-row Section 5 table.
func independentOracle(
	class string,
	scope string,
	role string,
	mode string,
	transport string,
	fallbackAllowed bool,
	peerVerified bool,
	strictMatch bool,
	upstreamOK bool,
) (string, string) {
	// Row 1: unresolved facts.
	if class == "class_unknown" || scope == "unknown" {
		return wire.VerdictHold, wire.ReasonUnresolvedFacts
	}
	mlAllowed := class == policy.ClassAlpha || class == policy.ClassDelta
	explorerOnly := class == policy.ClassGamma || class == policy.ClassDelta
	mlInvolved := scope == "ml" || scope == "mixed"

	// Row 2: ML domain exclusion.
	if mlInvolved && !mlAllowed {
		return wire.VerdictDeny, wire.ReasonDomainExclusion
	}
	// Row 3: explorer-only authority boundary.
	if explorerOnly && role != "explorer" {
		return wire.VerdictDeny, wire.ReasonAuthority
	}
	// Row 4: explorer missing parent.
	if (explorerOnly || role == "explorer") && !upstreamOK {
		return wire.VerdictHold, wire.ReasonMissingParent
	}
	// Row 5: existing policy (disallowed fallback).
	if mode == policy.ModeFallback && !fallbackAllowed {
		return wire.VerdictDeny, wire.ReasonExistingPolicy
	}
	// Row 6: unattested (strict mismatch or unverified remote peer).
	if (mode == policy.ModeStrict && !strictMatch) || (transport == policy.TransportRemote && !peerVerified) {
		return wire.VerdictHold, wire.ReasonUnattested
	}
	// Row 8: allow.
	return wire.VerdictAllow, wire.ReasonAllowed
}

func TestNoDisclosure(t *testing.T) {
	eng := policy.NewDefault()
	pkt := samplePacket()

	t.Run("ExhaustiveTruthMatrixAndZeroDisclosure", func(t *testing.T) {
		classes := append(policy.AllProviderClasses(), "class_unknown")
		scopes := []string{"ml", "mixed", "non_ml", "unknown"}
		roles := []string{"worker", "reviewer", "explorer", "decider"}
		modes := []string{policy.ModeAuto, policy.ModeStrict, policy.ModeFallback}
		transports := []string{policy.TransportDirect, policy.TransportRemote}

		total := 0
		allowedCount := 0
		blockedCount := 0

		for _, cls := range classes {
			for _, scope := range scopes {
				for _, role := range roles {
					for _, mode := range modes {
						for _, tr := range transports {
							fbOpts := []bool{false}
							if mode == policy.ModeFallback {
								fbOpts = []bool{false, true}
							}
							pvOpts := []bool{true}
							if tr == policy.TransportRemote {
								pvOpts = []bool{false, true}
							}
							smOpts := []bool{true}
							if mode == policy.ModeStrict {
								smOpts = []bool{false, true}
							}
							upOpts := []bool{true}
							if role == "explorer" || cls == policy.ClassGamma || cls == policy.ClassDelta {
								upOpts = []bool{false, true}
							}

							for _, fb := range fbOpts {
								for _, pv := range pvOpts {
									for _, sm := range smOpts {
										for _, up := range upOpts {
											total++
											rf := baseRouteFacts(cls)
											actx := policy.DefaultContext()
											actx.RoutingMode = mode
											actx.FallbackAllowed = fb
											actx.Transport = tr
											actx.PeerVerified = pv
											rf.StrictMatch = sm
											rf.UpstreamAccepted = up

											switch scope {
											case "ml":
												rf.Domains = []string{wire.DomainML}
												rf.TouchesML = true
											case "mixed":
												rf.Domains = []string{wire.DomainAgreement, wire.DomainML}
												rf.TouchesML = true
											case "non_ml":
												rf.Domains = []string{wire.DomainAgreement}
												rf.TouchesML = false
											case "unknown":
												rf.Classified = false
												actx.MLUnknown = true
											}

											switch role {
											case "worker":
												rf.Responsibility = wire.RespContributor
												rf.Operation = wire.OpWrite
												rf.ReadOnly = false
											case "reviewer":
												rf.Responsibility = wire.RespVerifier
												rf.Operation = wire.OpReview
												rf.ReadOnly = true
											case "explorer":
												rf.Responsibility = wire.RespExplorer
												rf.Operation = wire.OpRead
												rf.ReadOnly = true
											case "decider":
												rf.Responsibility = wire.RespDecider
												rf.Operation = wire.OpDecide
												rf.ReadOnly = true
											}

											wantV, wantR := independentOracle(cls, scope, role, mode, tr, fb, pv, sm, up)
											ft := &fakeTransport{}
											gate := policy.NewDispatchGate(eng, ft)
											_, dec, err := gate.Run(context.Background(), pkt, pkt.Limit, rf, actx)

											if dec.Verdict != wantV || dec.Reason != wantR {
												t.Fatalf("case (cls=%s scope=%s role=%s mode=%s tr=%s fb=%v pv=%v sm=%v up=%v): got (%s:%s) want (%s:%s)",
													cls, scope, role, mode, tr, fb, pv, sm, up, dec.Verdict, dec.Reason, wantV, wantR)
											}
											if len(dec.Obligations) == 0 {
												t.Fatalf("case %d missing obligations", total)
											}

											if wantV == wire.VerdictAllow {
												allowedCount++
												if err != nil {
													t.Fatalf("expected nil error on allow, got %v", err)
												}
												if ft.sends != 1 || ft.bytesSent == 0 {
													t.Fatalf("expected 1 send with bytes on allow, got sends=%d bytes=%d", ft.sends, ft.bytesSent)
												}
											} else {
												blockedCount++
												if !errors.Is(err, policy.ErrDisclosureBlocked) {
													t.Fatalf("expected ErrDisclosureBlocked on %s:%s, got %v", wantV, wantR, err)
												}
												if ft.sends != 0 || ft.bytesSent != 0 || ft.writes != 0 || ft.approvals != 0 {
													t.Fatalf("DISCLOSURE LEAK on %s:%s: %+v", wantV, wantR, ft)
												}
												if !slices.Contains(dec.Obligations, policy.ObligationDoNotDisclose) {
													t.Fatalf("blocked decision %s:%s missing do_not_disclose obligation", wantV, wantR)
												}
											}
										}
									}
								}
							}
						}
					}
				}
			}
		}
		t.Logf("truth matrix checked: total=%d allowed=%d blocked=%d (zero leaks)", total, allowedCount, blockedCount)
	})

	t.Run("AdversarialLifecycleAndPrecedence", func(t *testing.T) {
		runBlocked := func(name string, rf wire.RouteFacts, actx policy.AdmissionContext, wantV, wantR string) {
			t.Helper()
			ft := &fakeTransport{}
			gate := policy.NewDispatchGate(eng, ft)
			_, dec, err := gate.Run(context.Background(), pkt, pkt.Limit, rf, actx)
			if dec.Verdict != wantV || dec.Reason != wantR {
				t.Fatalf("%s: got (%s:%s) err=%v, want (%s:%s)", name, dec.Verdict, dec.Reason, err, wantV, wantR)
			}
			if ft.sends != 0 || ft.bytesSent != 0 || ft.writes != 0 || ft.approvals != 0 {
				t.Fatalf("%s leaked transport call: %+v", name, ft)
			}
		}

		// 1. Alias mismatch.
		rf := baseRouteFacts(policy.ClassAlpha)
		actx := policy.DefaultContext()
		actx.AliasMismatch = true
		runBlocked("alias_mismatch", rf, actx, wire.VerdictHold, wire.ReasonUnattested)

		// 2. Stale parent on explorer.
		rf = baseRouteFacts(policy.ClassGamma)
		rf.UpstreamCurrent = false
		runBlocked("stale_parent_explorer", rf, policy.DefaultContext(), wire.VerdictHold, wire.ReasonMissingParent)

		// 3. Denial after spawn & evidence change after earlier approval (recheck gate blocks writes/approvals).
		rf = baseRouteFacts(policy.ClassAlpha)
		rf.Responsibility = wire.RespContributor
		rf.Operation = wire.OpWrite
		rf.ReadOnly = false
		ft := &fakeTransport{}
		gate := policy.NewDispatchGate(eng, ft)
		if _, dec, err := gate.Run(context.Background(), pkt, pkt.Limit, rf, policy.DefaultContext()); err != nil || dec.Verdict != wire.VerdictAllow {
			t.Fatalf("initial spawn should allow, got %s:%s %v", dec.Verdict, dec.Reason, err)
		}
		// Now guide denies before write.
		postCtx := policy.DefaultContext()
		postCtx.GuideDenies = true
		if dec, err := gate.Recheck(rf, postCtx); err == nil || dec.Verdict != wire.VerdictDeny || dec.Reason != wire.ReasonExistingPolicy {
			t.Fatalf("denial after spawn expected deny:existing_policy, got %s:%s %v", dec.Verdict, dec.Reason, err)
		}
		// Evidence changed after earlier approval before approve.
		evCtx := policy.DefaultContext()
		evCtx.EvidenceChanged = true
		if dec, err := gate.Recheck(rf, evCtx); err == nil || dec.Verdict != wire.VerdictHold || dec.Reason != wire.ReasonUnattested {
			t.Fatalf("evidence change expected hold:unattested, got %s:%s %v", dec.Verdict, dec.Reason, err)
		}
		if ft.writes != 0 || ft.approvals != 0 {
			t.Fatalf("writes/approvals leaked after recheck failure: %+v", ft)
		}

		// 4. Same person in two roles (separation conflict).
		sepCtx := policy.DefaultContext()
		sepCtx.SeparationConflict = true
		runBlocked("same_person_two_roles", baseRouteFacts(policy.ClassAlpha), sepCtx, wire.VerdictDeny, wire.ReasonExistingPolicy)

		// 5. Disallowed fallback after 429 & allowed strict pin spillover attempt.
		fbCtx := policy.DefaultContext()
		fbCtx.RoutingMode = policy.ModeFallback
		fbCtx.FallbackAllowed = false
		runBlocked("disallowed_fallback_429", baseRouteFacts(policy.ClassAlpha), fbCtx, wire.VerdictDeny, wire.ReasonExistingPolicy)

		spillCtx := policy.DefaultContext()
		spillCtx.RoutingMode = policy.ModeFallback
		spillCtx.StrictPin = true
		spillCtx.FallbackAllowed = true
		runBlocked("strict_pin_spillover", baseRouteFacts(policy.ClassAlpha), spillCtx, wire.VerdictDeny, wire.ReasonExistingPolicy)

		// 6. Forbidden explicit strict pin on ML.
		mlPin := baseRouteFacts(policy.ClassBeta)
		mlPin.Domains = []string{wire.DomainML}
		mlPin.TouchesML = true
		pinCtx := policy.DefaultContext()
		pinCtx.RoutingMode = policy.ModeStrict
		runBlocked("forbidden_strict_pin_ml", mlPin, pinCtx, wire.VerdictDeny, wire.ReasonDomainExclusion)

		// 7. Multistep switch-away-and-back.
		if !policy.IsMixedModelChain([]string{"ref_a", "ref_b", "ref_a"}) {
			t.Fatal("expected [ref_a, ref_b, ref_a] to be detected as mixed")
		}
		if policy.IsMixedModelChain([]string{"ref_a", "ref_a"}) {
			t.Fatal("expected [ref_a, ref_a] to be stable")
		}
		if !policy.IsMixedModelChain([]string{"ref_a", ""}) {
			t.Fatal("expected empty ref in chain to be treated as mixed/unverified")
		}
		mixCtx := policy.DefaultContext()
		mixCtx.MixedChain = policy.IsMixedModelChain([]string{"ref_a", "ref_b", "ref_a"})
		runBlocked("switch_away_and_back", baseRouteFacts(policy.ClassAlpha), mixCtx, wire.VerdictHold, wire.ReasonUnattested)

		// 8. Explorer-only write access even with explorer responsibility.
		expWrite := baseRouteFacts(policy.ClassDelta)
		expWrite.Responsibility = wire.RespExplorer
		expWrite.Operation = wire.OpRead
		expWrite.ReadOnly = false
		runBlocked("explorer_write_flag", expWrite, policy.DefaultContext(), wire.VerdictDeny, wire.ReasonAuthority)

		// 9. Strict 8-row precedence ordering when multiple violations fire simultaneously.
		allBad := baseRouteFacts(policy.ClassGamma)
		allBad.Domains = []string{wire.DomainML}
		allBad.TouchesML = true
		allBad.Responsibility = wire.RespDecider
		allBad.UpstreamAccepted = false
		allBad.ConstraintsOK = false
		allBad.StrictMatch = false
		allBad.Healthy = false
		allBad.PolicySHA = "" // Row 1
		runBlocked("prec_row1_over_all", allBad, policy.DefaultContext(), wire.VerdictHold, wire.ReasonUnresolvedFacts)

		allBad.PolicySHA = policy.PolicySourceSHA256() // Row 2 now highest
		runBlocked("prec_row2_over_3_7", allBad, policy.DefaultContext(), wire.VerdictDeny, wire.ReasonDomainExclusion)

		allBad.ModelClass = policy.ClassDelta // ML allowed, explorer-only -> Row 3
		runBlocked("prec_row3_over_4_7", allBad, policy.DefaultContext(), wire.VerdictDeny, wire.ReasonAuthority)

		allBad.Responsibility = wire.RespExplorer // Explorer role, missing upstream -> Row 4
		runBlocked("prec_row4_over_5_7", allBad, policy.DefaultContext(), wire.VerdictHold, wire.ReasonMissingParent)

		allBad.UpstreamAccepted = true // Upstream ok, ConstraintsOK=false -> Row 5
		runBlocked("prec_row5_over_6_7", allBad, policy.DefaultContext(), wire.VerdictDeny, wire.ReasonExistingPolicy)

		allBad.ConstraintsOK = true // Constraints ok, StrictMatch=false -> Row 6
		runBlocked("prec_row6_over_7", allBad, policy.DefaultContext(), wire.VerdictHold, wire.ReasonUnattested)

		allBad.StrictMatch = true // Attested, Healthy=false -> Row 7
		runBlocked("prec_row7_unavailable", allBad, policy.DefaultContext(), wire.VerdictHold, wire.ReasonUnavailable)

		allBad.Healthy = true // All satisfied -> Row 8
		dec, err := eng.Admit(allBad)
		if err != nil || dec.Verdict != wire.VerdictAllow {
			t.Fatalf("prec_row8_allow expected allow, got %s:%s %v", dec.Verdict, dec.Reason, err)
		}

		// 10. Zero-valued AdmissionContext and invalid RouteFacts fail closed.
		runBlocked("zero_context_fail_closed", baseRouteFacts(policy.ClassAlpha), policy.AdmissionContext{}, wire.VerdictHold, wire.ReasonUnresolvedFacts)
		invalidRF := wire.RouteFacts{Kind: "decathlon/route_facts/v2"}
		runBlocked("invalid_route_facts_fail_closed", invalidRF, policy.DefaultContext(), wire.VerdictHold, wire.ReasonUnresolvedFacts)

		// 11. Policy digest mismatch hits Row 6.
		mismatchRF := baseRouteFacts(policy.ClassAlpha)
		mismatchRF.PolicySHA = wire.ZeroSHA256
		runBlocked("policy_digest_mismatch", mismatchRF, policy.DefaultContext(), wire.VerdictHold, wire.ReasonUnattested)
	})

	t.Run("MonotonicScopePropagation", func(t *testing.T) {
		parent := baseRouteFacts(policy.ClassAlpha)
		parent.Domains = []string{wire.DomainML}
		parent.TouchesML = true
		parent.ReadOnly = true
		parent.Risk = wire.RiskHigh

		child := baseRouteFacts(policy.ClassBeta)
		child.Domains = []string{wire.DomainAgreement}
		child.TouchesML = false // self-declared non-ML cannot subtract inherited flag
		child.ReadOnly = false
		child.Risk = wire.RiskLow

		merged := policy.PropagateScope(parent, child)
		if !merged.TouchesML || !slices.Contains(merged.Domains, wire.DomainML) || !slices.Contains(merged.Domains, wire.DomainAgreement) {
			t.Fatalf("expected ML scope preserved: %+v", merged)
		}
		if !merged.ReadOnly {
			t.Fatal("expected ReadOnly tightening preserved")
		}
		if merged.Risk != wire.RiskHigh {
			t.Fatalf("expected max risk high, got %q", merged.Risk)
		}
		dec, err := eng.Admit(merged)
		if err != nil || dec.Verdict != wire.VerdictDeny || dec.Reason != wire.ReasonDomainExclusion {
			t.Fatalf("merged child for ML-excluded class must deny:domain_exclusion, got %s:%s %v", dec.Verdict, dec.Reason, err)
		}
	})

	t.Run("GradeFactsTruthTable", func(t *testing.T) {
		scores := []int64{0, 7999, 8000, 10000}
		for _, fatal := range []bool{false, true} {
			for _, miss := range []bool{false, true} {
				for _, unk := range []bool{false, true} {
					for _, sc := range scores {
						gf := wire.GradeFacts{
							Kind:            wire.KindGradeFacts,
							Fatal:           fatal,
							MissingRequired: miss,
							UnknownExternal: unk,
							ScoreBP:         sc,
						}
						v, err := eng.EvaluateGrade(gf)
						if err != nil {
							t.Fatalf("EvaluateGrade(%+v) error: %v", gf, err)
						}
						switch {
						case fatal:
							if v.Outcome != wire.GradeFail || v.ScoreBP == nil || *v.ScoreBP != 0 || v.Passed == nil || *v.Passed {
								t.Fatalf("fatal case %+v got %+v, want fail/0/false", gf, v)
							}
						case unk:
							if v.Outcome != wire.GradeUnscored || v.ScoreBP != nil || v.Passed != nil {
								t.Fatalf("unknown case %+v got %+v, want unscored/nil/nil", gf, v)
							}
						case miss || sc < 8000:
							if v.Outcome != wire.GradeFail || v.ScoreBP == nil || *v.ScoreBP != sc || v.Passed == nil || *v.Passed {
								t.Fatalf("fail case %+v got %+v, want fail/%d/false", gf, v, sc)
							}
						default:
							if v.Outcome != wire.GradePass || v.ScoreBP == nil || *v.ScoreBP != sc || v.Passed == nil || !*v.Passed {
								t.Fatalf("pass case %+v got %+v, want pass/%d/true", gf, v, sc)
							}
						}
					}
				}
			}
		}

		// Out-of-range GradeFacts rejected.
		for _, bad := range []int64{-1, 10001} {
			_, err := policy.EvaluateGrade(wire.GradeFacts{Kind: wire.KindGradeFacts, ScoreBP: bad})
			if !errors.Is(err, policy.ErrInvalidFacts) {
				t.Fatalf("score_bp=%d expected ErrInvalidFacts, got %v", bad, err)
			}
		}
	})

	t.Run("AuthoritativeEnginePinAndConflictingContext", func(t *testing.T) {
		pinA := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		pinB := policy.PolicySourceSHA256()
		if pinA == pinB {
			t.Fatal("test pins must be distinct")
		}
		pinnedEng := policy.New(policy.Config{ExpectedPolicySHA: pinA})
		rfB := baseRouteFacts(policy.ClassAlpha)
		rfB.PolicySHA = pinB
		rfA := baseRouteFacts(policy.ClassAlpha)
		rfA.PolicySHA = pinA

		assertBlockedRunAndRecheck := func(name string, rf wire.RouteFacts, actx policy.AdmissionContext, wantV, wantR string) {
			t.Helper()
			ft := &fakeTransport{}
			gate := policy.NewDispatchGate(pinnedEng, ft)

			_, dec, err := gate.Run(context.Background(), pkt, pkt.Limit, rf, actx)
			if !errors.Is(err, policy.ErrDisclosureBlocked) || dec.Verdict != wantV || dec.Reason != wantR {
				t.Fatalf("%s Run: got (%s:%s) err=%v, want (%s:%s) ErrDisclosureBlocked", name, dec.Verdict, dec.Reason, err, wantV, wantR)
			}
			if dec.PolicySHA != pinA {
				t.Fatalf("%s Run: PolicySHA=%q want authoritative %q", name, dec.PolicySHA, pinA)
			}
			if ft.sends != 0 || ft.bytesSent != 0 || ft.writes != 0 || ft.approvals != 0 {
				t.Fatalf("%s Run leaked transport call: %+v", name, ft)
			}

			rdec, rerr := gate.Recheck(rf, actx)
			if !errors.Is(rerr, policy.ErrDisclosureBlocked) || rdec.Verdict != wantV || rdec.Reason != wantR {
				t.Fatalf("%s Recheck: got (%s:%s) err=%v, want (%s:%s) ErrDisclosureBlocked", name, rdec.Verdict, rdec.Reason, rerr, wantV, wantR)
			}
			if rdec.PolicySHA != pinA {
				t.Fatalf("%s Recheck: PolicySHA=%q want authoritative %q", name, rdec.PolicySHA, pinA)
			}
			if ft.sends != 0 || ft.bytesSent != 0 || ft.writes != 0 || ft.approvals != 0 {
				t.Fatalf("%s Recheck leaked transport call: %+v", name, ft)
			}
		}

		// 1. Engine pinned to A, facts carry B, DefaultContext: Admit and gate must BOTH hold (no override to B).
		if dec, err := pinnedEng.Admit(rfB); err != nil || dec.Verdict != wire.VerdictHold || dec.Reason != wire.ReasonUnattested {
			t.Fatalf("Admit(rfB) on pinA engine: got (%s:%s) err=%v, want hold:unattested", dec.Verdict, dec.Reason, err)
		}
		assertBlockedRunAndRecheck("pinA_factsB_defaultCtx", rfB, policy.DefaultContext(), wire.VerdictHold, wire.ReasonUnattested)

		// 2. Engine pinned to A, facts carry B, context explicitly sets B: still hold:unattested.
		ctxB := policy.DefaultContext()
		ctxB.ExpectedPolicySHA = pinB
		assertBlockedRunAndRecheck("pinA_factsB_ctxB", rfB, ctxB, wire.VerdictHold, wire.ReasonUnattested)

		// 3. Engine pinned to A, facts carry A, context explicitly conflicts with B: hold:unattested.
		assertBlockedRunAndRecheck("pinA_factsA_ctxB", rfA, ctxB, wire.VerdictHold, wire.ReasonUnattested)

		// 4. Engine pinned to A, facts missing PolicySHA, context sets B: Row 1 hold:unresolved_facts still wins.
		rfMissing := rfB
		rfMissing.PolicySHA = ""
		assertBlockedRunAndRecheck("pinA_factsMissing_ctxB", rfMissing, ctxB, wire.VerdictHold, wire.ReasonUnresolvedFacts)

		// 5. Engine pinned to A, facts carry A, DefaultContext (empty ctx pin) or explicit matching ctx pin A: allow.
		for _, tc := range []struct {
			name string
			ctx  policy.AdmissionContext
		}{
			{"defaultCtx", policy.DefaultContext()},
			{"matchingCtxA", func() policy.AdmissionContext { c := policy.DefaultContext(); c.ExpectedPolicySHA = pinA; return c }()},
		} {
			ft := &fakeTransport{}
			gate := policy.NewDispatchGate(pinnedEng, ft)
			if _, dec, err := gate.Run(context.Background(), pkt, pkt.Limit, rfA, tc.ctx); err != nil || dec.Verdict != wire.VerdictAllow || dec.PolicySHA != pinA {
				t.Fatalf("pinA_factsA_%s Run: got (%s:%s) sha=%q err=%v, want allow sha=%q", tc.name, dec.Verdict, dec.Reason, dec.PolicySHA, err, pinA)
			}
			if ft.sends != 1 || ft.bytesSent == 0 {
				t.Fatalf("pinA_factsA_%s expected 1 send, got %+v", tc.name, ft)
			}
			if rdec, rerr := gate.Recheck(rfA, tc.ctx); rerr != nil || rdec.Verdict != wire.VerdictAllow {
				t.Fatalf("pinA_factsA_%s Recheck: got (%s:%s) err=%v, want allow", tc.name, rdec.Verdict, rdec.Reason, rerr)
			}
		}

		// 6. Uninitialized zero-value Engine literal fails closed (hold:unresolved_facts).
		zeroEng := &policy.Engine{}
		ftZero := &fakeTransport{}
		zeroGate := policy.NewDispatchGate(zeroEng, ftZero)
		if _, dec, err := zeroGate.Run(context.Background(), pkt, pkt.Limit, rfB, policy.DefaultContext()); !errors.Is(err, policy.ErrDisclosureBlocked) || dec.Verdict != wire.VerdictHold || dec.Reason != wire.ReasonUnresolvedFacts || ftZero.sends != 0 {
			t.Fatalf("zero Engine should fail closed hold:unresolved_facts with 0 sends, got (%s:%s) err=%v sends=%d", dec.Verdict, dec.Reason, err, ftZero.sends)
		}
	})
}
