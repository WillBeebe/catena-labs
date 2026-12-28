package plan_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/plan"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

func sampleProtocol() wire.Protocol {
	return wire.Protocol{
		Kind:                  wire.KindProtocol,
		ID:                    "proto_q0_anon_v1",
		Suite:                 "q0",
		SourceRevision:        "0232e5e2d65d",
		SourceDigest:          wire.DigestBytes([]byte("source-v1")),
		SplitRegistry:         map[string]string{"fam_shared_01": wire.SplitCalibration},
		TreatmentRosterDigest: wire.DigestBytes([]byte("roster-anon-9")),
		IdentityRevision:      "id_v1",
		PolicyRevision:        "pol_v1",
		PolicySHA:             wire.DigestBytes([]byte("policy-v1")),
		Tools:                 []string{"fixture_playback"},
		ModelEffortPolicy:     "neutral_anonymous",
		CostUnits:             []string{"fixture_tokens"},
		Hypotheses:            []string{"h1_paired_contrast"},
		Contrasts:             []string{"arm_01_vs_arm_02"},
		Thresholds:            map[string]int64{"pass_bp": 8000},
		StoppingRules:         []string{"fixed_horizon"},
		SampleTarget:          1410,
		RandomizationSeed:     41,
		GraderVersion:         "v1",
		FreezeTimeUnixNS:      1735315200000000000,
		Approvers:             []string{"human_reviewer_a"},
	}
}

func TestSlotArithmetic(t *testing.T) {
	t.Run("Canonical9Panels1410AndPilot14InsideTotal", func(t *testing.T) {
		lengths := plan.DefaultAnonymousPanelLengths()
		total, err := plan.CountPanelSlots(lengths, 3)
		if err != nil {
			t.Fatalf("CountPanelSlots: %v", err)
		}
		if total != 1410 {
			t.Fatalf("expected 1410 slots (470 x 3), got %d", total)
		}

		proto := sampleProtocol()
		caps := plan.CapSpec{
			MaxTotalSlots: 1410,
			BucketCaps:    map[string]int64{"fixture_tokens": 1410},
		}
		spec, err := plan.BuildCanonicalAnonymousSpec(proto, 41, 7, 3, caps)
		if err != nil {
			t.Fatalf("BuildCanonicalAnonymousSpec: %v", err)
		}
		sched, err := plan.BuildSchedule(spec)
		if err != nil {
			t.Fatalf("BuildSchedule: %v", err)
		}
		if sched.TotalSlots != 1410 || len(sched.Slots) != 1410 || len(sched.Blinded) != 1410 {
			t.Fatalf("unexpected total slots: total=%d slots=%d blinded=%d", sched.TotalSlots, len(sched.Slots), len(sched.Blinded))
		}
		if len(sched.Tranches) != 2 {
			t.Fatalf("expected 2 tranches (pilot + main), got %d", len(sched.Tranches))
		}
		pilot := sched.Tranches[0]
		mainTr := sched.Tranches[1]
		if pilot.TrancheID != "tranche_pilot" || pilot.SlotCount != 14 || pilot.PairCount != 7 {
			t.Fatalf("unexpected pilot tranche: id=%s slots=%d pairs=%d (want 14 slots, 7 pairs)", pilot.TrancheID, pilot.SlotCount, pilot.PairCount)
		}
		if mainTr.TrancheID != "tranche_main" || mainTr.SlotCount != 1396 {
			t.Fatalf("unexpected main tranche: id=%s slots=%d (want 1396 inside 1410 total)", mainTr.TrancheID, mainTr.SlotCount)
		}
		if pilot.SlotCount+mainTr.SlotCount != sched.TotalSlots {
			t.Fatalf("tranche sum %d != total %d", pilot.SlotCount+mainTr.SlotCount, sched.TotalSlots)
		}
		if sched.Caps.RemainingSlots != 0 || sched.Caps.RemainingBuckets["fixture_tokens"] != 0 {
			t.Fatalf("expected 0 remaining cap headroom on exact 1410 cap, got %+v", sched.Caps)
		}
		if err := plan.VerifySchedule(sched, proto); err != nil {
			t.Fatalf("VerifySchedule failed: %v", err)
		}

		// Compact header must serialize strictly under wire.MaxRecordBytes and round-trip identically.
		hdr, err := sched.Header()
		if err != nil {
			t.Fatalf("Header: %v", err)
		}
		hdrBytes, err := wire.CanonicalMarshal(hdr)
		if err != nil {
			t.Fatalf("CanonicalMarshal(header): %v", err)
		}
		var round plan.ScheduleHeader
		if err := wire.DecodeStrict(hdrBytes, &round); err != nil {
			t.Fatalf("DecodeStrict(header): %v", err)
		}
		if sha, _ := wire.CanonicalSHA256(round); sha != sched.ScheduleSHA {
			t.Fatalf("header round-trip sha mismatch: %s vs %s", sha, sched.ScheduleSHA)
		}
		// Independently verify per-panel slot totals and RequireShared empty-CaseIDs intersection.
		for i, n := range lengths {
			pid := fmt.Sprintf("panel_%02d", i+1)
			if got := sched.Caps.PerPanelSlots[pid]; got != n*3 {
				t.Fatalf("panel %s slots=%d want %d", pid, got, n*3)
			}
		}
		interSpec, err := plan.BuildCanonicalAnonymousSpec(proto, 41, 7, 3, caps)
		if err != nil {
			t.Fatal(err)
		}
		interSpec.Tranches[0].CaseIDs = nil
		interSpec.Tranches[0].RequireShared = true
		interSched, err := plan.BuildSchedule(interSpec)
		if err != nil {
			t.Fatalf("BuildSchedule(RequireShared empty CaseIDs): %v", err)
		}
		if interSched.ScheduleSHA != sched.ScheduleSHA {
			t.Fatalf("empty-CaseIDs RequireShared mismatch: %s vs %s", interSched.ScheduleSHA, sched.ScheduleSHA)
		}
		t.Logf("canonical protocol_sha=%s schedule_sha=%s header_bytes=%d", sched.ProtocolSHA, sched.ScheduleSHA, len(hdrBytes))
	})

	t.Run("DeterminismOrderInvarianceBlindingAndChunking", func(t *testing.T) {
		proto := sampleProtocol()
		caps := plan.CapSpec{
			MaxTotalSlots: 1410,
			BucketCaps:    map[string]int64{"fixture_tokens": 1410},
		}
		specA, err := plan.BuildCanonicalAnonymousSpec(proto, 41, 7, 3, caps)
		if err != nil {
			t.Fatal(err)
		}
		specA.MaxTrancheSize = 200

		// Reverse panels and cases inside specB to prove input-order invariance.
		specB, err := plan.BuildCanonicalAnonymousSpec(proto, 41, 7, 3, caps)
		if err != nil {
			t.Fatal(err)
		}
		specB.MaxTrancheSize = 200
		slices.Reverse(specB.Panels)
		for i := range specB.Panels {
			slices.Reverse(specB.Panels[i].Cases)
		}

		sA, err := plan.BuildSchedule(specA)
		if err != nil {
			t.Fatal(err)
		}
		sB, err := plan.BuildSchedule(specB)
		if err != nil {
			t.Fatal(err)
		}
		if sA.ScheduleSHA != sB.ScheduleSHA {
			t.Fatalf("schedule_sha not invariant to input ordering: %s vs %s", sA.ScheduleSHA, sB.ScheduleSHA)
		}
		if err := plan.VerifySchedule(sA, proto); err != nil {
			t.Fatalf("VerifySchedule(chunked): %v", err)
		}
		for _, tr := range sA.Tranches {
			if tr.SlotCount > 200 {
				t.Fatalf("tranche %s exceeded MaxTrancheSize 200: %d", tr.TrancheID, tr.SlotCount)
			}
		}

		// Verify blinded assignment view never leaks panel_id, arm_id, or unkeyed slot_id.
		blindRaw, err := json.Marshal(sA.Blinded)
		if err != nil {
			t.Fatal(err)
		}
		blindStr := string(blindRaw)
		for _, secret := range []string{"panel_01", "panel_02", "arm_01", "arm_02", "slot_id", sA.Slots[0].Slot.SlotID} {
			if strings.Contains(blindStr, secret) {
				t.Fatalf("blinded assignment leaked %q", secret)
			}
		}
		// Verify Schedule.Unblind resolves each BlindID back to its PlannedSlot.
		for _, b := range sA.Blinded[:20] {
			ps, ok := sA.Unblind(b.BlindID)
			if !ok || ps.BlindID != b.BlindID || ps.OrderIndex != b.OrderIndex || ps.Slot.PairKey != b.PairKey {
				t.Fatalf("Unblind(%s) mismatch: ok=%v ps=%+v b=%+v", b.BlindID, ok, ps, b)
			}
		}

		// Changing seed changes blinded order while keeping identical sorted SlotID set.
		specC, err := plan.BuildCanonicalAnonymousSpec(proto, 42, 7, 3, caps)
		if err != nil {
			t.Fatal(err)
		}
		specC.MaxTrancheSize = 200
		sC, err := plan.BuildSchedule(specC)
		if err != nil {
			t.Fatal(err)
		}
		if sC.ScheduleSHA == sA.ScheduleSHA {
			t.Fatal("changing seed must change ScheduleSHA/blinded assignment")
		}
		if slices.Equal(sA.Tranches[0].BlindOrder, sC.Tranches[0].BlindOrder) {
			t.Fatal("changing seed produced identical pilot blind order")
		}
		for i := range sA.Slots {
			if sA.Slots[i].Slot.SlotID != sC.Slots[i].Slot.SlotID {
				t.Fatalf("changing seed altered canonical SlotID at %d", i)
			}
		}
	})

	t.Run("RejectDuplicateSlotOvercommitAndChangedProtocol", func(t *testing.T) {
		proto := sampleProtocol()
		caps := plan.CapSpec{
			MaxTotalSlots: 1410,
			BucketCaps:    map[string]int64{"fixture_tokens": 1410},
		}

		// 1. Overcommit total slots (1409 < 1410).
		lowCaps := caps
		lowCaps.MaxTotalSlots = 1409
		specLow, _ := plan.BuildCanonicalAnonymousSpec(proto, 41, 7, 3, lowCaps)
		if _, err := plan.BuildSchedule(specLow); !errors.Is(err, plan.ErrOvercommit) {
			t.Fatalf("expected ErrOvercommit for total slots, got %v", err)
		}

		// 2. Overcommit bucket cap (1409 < 1410) and missing bucket cap.
		lowBucket := caps
		lowBucket.BucketCaps = map[string]int64{"fixture_tokens": 1409}
		specLB, _ := plan.BuildCanonicalAnonymousSpec(proto, 41, 7, 3, lowBucket)
		if _, err := plan.BuildSchedule(specLB); !errors.Is(err, plan.ErrOvercommit) {
			t.Fatalf("expected ErrOvercommit for bucket cap, got %v", err)
		}
		missingBucket := caps
		missingBucket.BucketCaps = map[string]int64{}
		specMB, _ := plan.BuildCanonicalAnonymousSpec(proto, 41, 7, 3, missingBucket)
		if _, err := plan.BuildSchedule(specMB); !errors.Is(err, plan.ErrOvercommit) {
			t.Fatalf("expected ErrOvercommit for missing bucket cap, got %v", err)
		}

		// 3. Per-panel cap overcommit (panel_01 has 90*3=270 slots).
		lowPanel := caps
		lowPanel.PerPanelCaps = map[string]int64{"panel_01": 269}
		specLP, _ := plan.BuildCanonicalAnonymousSpec(proto, 41, 7, 3, lowPanel)
		if _, err := plan.BuildSchedule(specLP); !errors.Is(err, plan.ErrOvercommit) {
			t.Fatalf("expected ErrOvercommit for per-panel cap, got %v", err)
		}

		// 4. Duplicate slot (two panels sharing same ArmID and CaseID).
		dupSpec, _ := plan.BuildCanonicalAnonymousSpec(proto, 41, 7, 3, caps)
		dupSpec.Panels[1].ArmID = dupSpec.Panels[0].ArmID
		if _, err := plan.BuildSchedule(dupSpec); !errors.Is(err, plan.ErrDuplicateSlot) {
			t.Fatalf("expected ErrDuplicateSlot for colliding arm/case, got %v", err)
		}

		// 5. Overlapping tranches selecting the same slot.
		ovSpec, _ := plan.BuildCanonicalAnonymousSpec(proto, 41, 7, 3, caps)
		ovSpec.Tranches = append(ovSpec.Tranches, plan.TrancheSelector{
			TrancheID:    "tranche_overlap",
			PanelIDs:     []string{"panel_01"},
			CaseIDs:      []string{"shared_01"},
			MaxReplicate: 1,
		})
		if _, err := plan.BuildSchedule(ovSpec); !errors.Is(err, plan.ErrTrancheOverlap) {
			t.Fatalf("expected ErrTrancheOverlap, got %v", err)
		}

		// 6. Non-shared case with RequireShared=true rejected.
		nsSpec, _ := plan.BuildCanonicalAnonymousSpec(proto, 41, 7, 3, caps)
		nsSpec.Tranches[0].CaseIDs = []string{"p01_c008"}
		if _, err := plan.BuildSchedule(nsSpec); !errors.Is(err, plan.ErrInvalidSpec) {
			t.Fatalf("expected ErrInvalidSpec for non-shared pilot case, got %v", err)
		}

		// 7. Split pair when BlockByPairKey=true rejected.
		spSpec, _ := plan.BuildCanonicalAnonymousSpec(proto, 41, 7, 3, caps)
		spSpec.Tranches[0].PanelIDs = []string{"panel_01"}
		spSpec.Tranches[0].RequireShared = false
		if _, err := plan.BuildSchedule(spSpec); !errors.Is(err, plan.ErrSplitPair) {
			t.Fatalf("expected ErrSplitPair, got %v", err)
		}

		// 8. Changed protocol rejected by VerifyProtocol and VerifySchedule.
		okSpec, _ := plan.BuildCanonicalAnonymousSpec(proto, 41, 7, 3, caps)
		sched, err := plan.BuildSchedule(okSpec)
		if err != nil {
			t.Fatal(err)
		}
		mutProto := proto
		mutProto.RandomizationSeed = 999
		if err := plan.VerifyProtocol(sched, mutProto); !errors.Is(err, plan.ErrProtocolChanged) {
			t.Fatalf("expected ErrProtocolChanged on mutated seed, got %v", err)
		}
		if err := plan.VerifySchedule(sched, mutProto); !errors.Is(err, plan.ErrProtocolChanged) {
			t.Fatalf("expected ErrProtocolChanged from VerifySchedule, got %v", err)
		}

		// 9. Overflow-safe CountPanelSlots.
		if _, err := plan.CountPanelSlots([]int64{math.MaxInt64, 1}, 1); !errors.Is(err, plan.ErrOvercommit) {
			t.Fatalf("expected ErrOvercommit on addition overflow, got %v", err)
		}
		if _, err := plan.CountPanelSlots([]int64{math.MaxInt64}, 2); !errors.Is(err, plan.ErrOvercommit) {
			t.Fatalf("expected ErrOvercommit on multiplication overflow, got %v", err)
		}

		// 10. Zero bucket cap permits 0 cost and rejects positive cost.
		zeroCapSpec, _ := plan.BuildCanonicalAnonymousSpec(proto, 41, 7, 3, plan.CapSpec{
			MaxTotalSlots: 1410,
			BucketCaps:    map[string]int64{"fixture_tokens": 1410, "gpu_sec": 0},
		})
		zeroCapSpec.Panels[0].Cases[0].CostUnits = map[string]int64{"fixture_tokens": 1, "gpu_sec": 0}
		if _, err := plan.BuildSchedule(zeroCapSpec); err != nil {
			t.Fatalf("zero cost under zero cap should succeed, got %v", err)
		}
		zeroCapSpec.Panels[0].Cases[0].CostUnits = map[string]int64{"fixture_tokens": 1, "gpu_sec": 1}
		if _, err := plan.BuildSchedule(zeroCapSpec); !errors.Is(err, plan.ErrOvercommit) {
			t.Fatalf("expected ErrOvercommit for positive cost under zero cap, got %v", err)
		}

		// 11. Duplicate (CaseID, VariantID, Condition) inside a single panel rejected even with distinct PacketSHA.
		dupCaseSpec, _ := plan.BuildCanonicalAnonymousSpec(proto, 41, 7, 3, caps)
		dupCase := dupCaseSpec.Panels[0].Cases[0]
		dupCase.PacketSHA = wire.DigestBytes([]byte("distinct-packet-sha"))
		dupCaseSpec.Panels[0].Cases = append(dupCaseSpec.Panels[0].Cases, dupCase)
		dupCaseSpec.Caps.MaxTotalSlots = 1413
		if _, err := plan.BuildSchedule(dupCaseSpec); !errors.Is(err, plan.ErrDuplicateSlot) {
			t.Fatalf("expected ErrDuplicateSlot for duplicate case inside panel, got %v", err)
		}

		// 12. Duplicate panel/case or unknown case in TrancheSelector rejected.
		dupPanelSel, _ := plan.BuildCanonicalAnonymousSpec(proto, 41, 7, 3, caps)
		dupPanelSel.Tranches[0].PanelIDs = []string{"panel_01", "panel_01"}
		if _, err := plan.BuildSchedule(dupPanelSel); !errors.Is(err, plan.ErrInvalidSpec) {
			t.Fatalf("expected ErrInvalidSpec for duplicate tranche panel, got %v", err)
		}
		unkCaseSel, _ := plan.BuildCanonicalAnonymousSpec(proto, 41, 7, 3, caps)
		unkCaseSel.Tranches[0].RequireShared = false
		unkCaseSel.Tranches[0].CaseIDs = []string{"does_not_exist"}
		if _, err := plan.BuildSchedule(unkCaseSel); !errors.Is(err, plan.ErrSlotNotFound) {
			t.Fatalf("expected ErrSlotNotFound for unknown tranche case, got %v", err)
		}

		// 13. VerifySchedule rejects tampered schedules even with recomputed ScheduleSHA.
		rehash := func(s *plan.Schedule) {
			h, err := s.Header()
			if err != nil {
				t.Fatalf("Header: %v", err)
			}
			sha, err := wire.CanonicalSHA256(h)
			if err != nil {
				t.Fatalf("CanonicalSHA256: %v", err)
			}
			s.ScheduleSHA = sha
		}
		cloneSched := func(src plan.Schedule) plan.Schedule {
			dst := src
			dst.Slots = slices.Clone(src.Slots)
			dst.Blinded = slices.Clone(src.Blinded)
			dst.Tranches = slices.Clone(src.Tranches)
			for i := range dst.Tranches {
				dst.Tranches[i].SlotIDs = slices.Clone(src.Tranches[i].SlotIDs)
				dst.Tranches[i].BlindOrder = slices.Clone(src.Tranches[i].BlindOrder)
				dst.Tranches[i].BucketTotals = maps.Clone(src.Tranches[i].BucketTotals)
			}
			return dst
		}

		tBlinded := cloneSched(sched)
		tBlinded.Blinded[0].PacketSHA = wire.DigestBytes([]byte("tampered"))
		rehash(&tBlinded)
		if err := plan.VerifySchedule(tBlinded, proto); !errors.Is(err, plan.ErrInvalidSchedule) {
			t.Fatalf("expected ErrInvalidSchedule for forged Blinded entry, got %v", err)
		}

		tCaps := cloneSched(sched)
		tCaps.Caps.RemainingSlots = 999
		rehash(&tCaps)
		if err := plan.VerifySchedule(tCaps, proto); !errors.Is(err, plan.ErrInvalidSchedule) {
			t.Fatalf("expected ErrInvalidSchedule for forged CapReport, got %v", err)
		}

		tOrder := cloneSched(sched)
		tOrder.Tranches[0].BlindOrder[0], tOrder.Tranches[0].BlindOrder[1] = tOrder.Tranches[0].BlindOrder[1], tOrder.Tranches[0].BlindOrder[0]
		rehash(&tOrder)
		if err := plan.VerifySchedule(tOrder, proto); !errors.Is(err, plan.ErrInvalidSchedule) {
			t.Fatalf("expected ErrInvalidSchedule for forged BlindOrder, got %v", err)
		}

		tPairs := cloneSched(sched)
		tPairs.Tranches[0].PairCount = 6
		rehash(&tPairs)
		if err := plan.VerifySchedule(tPairs, proto); !errors.Is(err, plan.ErrInvalidSchedule) {
			t.Fatalf("expected ErrInvalidSchedule for forged PairCount, got %v", err)
		}

		tRawSHA := cloneSched(sched)
		tRawSHA.ScheduleSHA = wire.DigestBytes([]byte("bad-sha"))
		if err := plan.VerifySchedule(tRawSHA, proto); !errors.Is(err, plan.ErrInvalidSchedule) {
			t.Fatalf("expected ErrInvalidSchedule for bad ScheduleSHA, got %v", err)
		}

		tBlindID := cloneSched(sched)
		tBlindID.Slots[0].BlindID = "arm_01_leaked"
		rehash(&tBlindID)
		if err := plan.VerifySchedule(tBlindID, proto); !errors.Is(err, plan.ErrInvalidSchedule) {
			t.Fatalf("expected ErrInvalidSchedule for forged BlindID, got %v", err)
		}

		// Forged split pair: build with BlockByPairKey=false, flip to true and rehash.
		unblockedSpec, _ := plan.BuildCanonicalAnonymousSpec(proto, 41, 7, 3, caps)
		unblockedSpec.BlockByPairKey = false
		unblockedSpec.Tranches[0].PanelIDs = []string{"panel_01"}
		unblockedSpec.Tranches[0].RequireShared = false
		unblockedSched, err := plan.BuildSchedule(unblockedSpec)
		if err != nil {
			t.Fatalf("unblocked split build: %v", err)
		}
		unblockedSched.BlockByPairKey = true
		rehash(&unblockedSched)
		if err := plan.VerifySchedule(unblockedSched, proto); !errors.Is(err, plan.ErrSplitPair) {
			t.Fatalf("expected ErrSplitPair for forged BlockByPairKey=true, got %v", err)
		}
	})

	t.Run("HygieneNoInitNoNetworkNoExecNoFloats", func(t *testing.T) {
		entries, err := os.ReadDir(".")
		if err != nil {
			t.Fatal(err)
		}
		fset := token.NewFileSet()
		for _, ent := range entries {
			name := ent.Name()
			if ent.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
				continue
			}
			raw, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			lower := strings.ToLower(string(raw))
			for _, bad := range []string{"/" + "usr/local/google", "float64", "float32"} {
				if strings.Contains(lower, bad) {
					t.Fatalf("%s contains forbidden token %q", name, bad)
				}
			}
			f, err := parser.ParseFile(fset, filepath.Clean(name), nil, 0)
			if err != nil {
				t.Fatalf("parse %s: %v", name, err)
			}
			for _, imp := range f.Imports {
				impPath := strings.Trim(imp.Path.Value, `"`)
				if strings.HasPrefix(impPath, "net") || impPath == "os/exec" {
					t.Fatalf("%s imports forbidden package %q", name, impPath)
				}
				if strings.Contains(impPath, ".") && impPath != "github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire" {
					t.Fatalf("%s imports non-wire package %q", name, impPath)
				}
			}
			for _, decl := range f.Decls {
				if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil && fn.Name.Name == "init" {
					t.Fatalf("%s declares forbidden init()", name)
				}
			}
		}
	})
}
