package c3

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math"
	"math/rand"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/WillBeebe/catena-labs/cogitamus/ada/f1"
	"github.com/WillBeebe/catena-labs/cogitamus/ada/memory"
	"github.com/WillBeebe/catena-labs/cogitamus/ada/memory/c3/internal/c3policy"
	"github.com/WillBeebe/catena-labs/cogitamus/ada/plan"
	"github.com/WillBeebe/catena-labs/cogitamus/ada/replay"
)

func TestFariPolicySHA256Pin(t *testing.T) {
	const (
		wantCompilerDep     = "github.com/WillBeebe/fari/wire v0.0.0-20261224061007-f0b860dd2fc2"
		wantCompilerSum     = "github.com/WillBeebe/fari/wire v0.0.0-20261224061007-f0b860dd2fc2 h1:dfYgK0lcXCWEE1xFDVTBuEnBFgxPxYurCzHPJ7iAv84="
		wantSourceDigest    = "b25c9f6dff99beaab6353512dac42ade2942cb6ebe8e767f97d5f15d5f151202"
		wantInterfaceDigest = "f9cf5f60e976e61b8f628705ac6a87e1d6a95ca75f18c1bf05b31547e730f3d9"
		wantPlanDigest      = "2d34c666b97e8185b311d3ee02a9232ae43d35eb49e4fa26272ed1207eaecd07"
		wantGeneratedSHA256 = "762661ee1f112ed15870c1d8317924eda26bce70c34297e184a551ef8deb17ec"
	)

	// 1. Pin compiler identity (go.mod version + go.sum hash) without PATH dependency.
	goModRaw, err := os.ReadFile("../../../../go.mod")
	if err != nil {
		t.Fatalf("read pinned ../../../../go.mod: %v", err)
	}
	if !strings.Contains(string(goModRaw), wantCompilerDep) {
		t.Fatalf("../../../../go.mod missing pinned compiler requirement %q", wantCompilerDep)
	}
	goSumRaw, err := os.ReadFile("../../../../go.sum")
	if err != nil {
		t.Fatalf("read pinned ../../../../go.sum: %v", err)
	}
	if !strings.Contains(string(goSumRaw), wantCompilerSum) {
		t.Fatalf("../../../../go.sum missing pinned compiler checksum %q", wantCompilerSum)
	}

	// 2. Pin Fari 5 edition header, ABI/module/target/schema/profile metadata, and all 3 compiler digests.
	raw, err := os.ReadFile("policy.fari")
	if err != nil {
		t.Fatalf("read policy.fari: %v", err)
	}
	if !strings.HasPrefix(string(raw), "fari 5\n") {
		t.Fatalf("policy.fari must declare fari 5 edition header")
	}
	if c3policy.FariABI != "fari.application/1" ||
		c3policy.FariEdition != "fari 5" ||
		c3policy.FariModule != "c3policy" ||
		c3policy.FariTarget != "go_lib" ||
		c3policy.FariSchemaVersion != "1" ||
		c3policy.FariCompilerProfile != "ada_memory_c3_policy" {
		t.Fatalf("unexpected generated metadata: abi=%q edition=%q mod=%q target=%q schema=%q profile=%q",
			c3policy.FariABI, c3policy.FariEdition, c3policy.FariModule, c3policy.FariTarget, c3policy.FariSchemaVersion, c3policy.FariCompilerProfile)
	}
	sum := sha256.Sum256(raw)
	got := hex.EncodeToString(sum[:])
	want := PolicySHA256()
	if got != want || want != wantSourceDigest {
		t.Fatalf("policy.fari SHA-256 mismatch: file=%s generated=%s pinned=%s (re-run go generate ./cogitamus/ada/memory/c3/...)", got, want, wantSourceDigest)
	}
	if c3policy.FariInterfaceDigest != wantInterfaceDigest {
		t.Fatalf("FariInterfaceDigest = %s, want pinned %s", c3policy.FariInterfaceDigest, wantInterfaceDigest)
	}
	if c3policy.FariPlanDigest != wantPlanDigest {
		t.Fatalf("FariPlanDigest = %s, want pinned %s", c3policy.FariPlanDigest, wantPlanDigest)
	}

	// 3. Enforce exact generated-file byte SHA-256 unconditionally (no PATH dependency).
	checkedIn, err := os.ReadFile("internal/c3policy/policy_gen.go")
	if err != nil {
		t.Fatalf("read internal/c3policy/policy_gen.go: %v", err)
	}
	genSum := sha256.Sum256(checkedIn)
	if genHex := hex.EncodeToString(genSum[:]); genHex != wantGeneratedSHA256 {
		t.Fatalf("internal/c3policy/policy_gen.go SHA-256 = %s, want pinned %s (re-run go generate ./cogitamus/ada/memory/c3/...)", genHex, wantGeneratedSHA256)
	}

	// 4. Require pinned compiler check + deterministic double-compile via go run (never silently skipped).
	env := append(os.Environ(), "GOWORK=off")
	chk := exec.Command("go", "run", "-mod=readonly", "github.com/WillBeebe/fari/wire/cmd/faric", "check", "-experimental-app", "policy.fari")
	chk.Env = env
	if out, err := chk.CombinedOutput(); err != nil {
		t.Fatalf("pinned faric check policy.fari failed: %v\n%s", err, out)
	}
	runCompile := func(runNum int) []byte {
		cmd := exec.Command("go", "run", "-mod=readonly", "github.com/WillBeebe/fari/wire/cmd/faric", "app", "-experimental-app", "-profile", "go", "-target", "go_lib", "-package", "c3policy", "-o", "-", "policy.fari")
		cmd.Env = env
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("pinned faric deterministic compile #%d failed: %v\nstderr: %s", runNum, err, stderr.String())
		}
		return out
	}
	gen1 := runCompile(1)
	gen2 := runCompile(2)
	if !bytes.Equal(gen1, gen2) {
		t.Fatalf("pinned faric go_lib compilation is non-deterministic across consecutive runs")
	}
	if !bytes.Equal(gen1, checkedIn) {
		t.Fatalf("internal/c3policy/policy_gen.go drifted from pinned faric output (re-run go generate ./cogitamus/ada/memory/c3/...)")
	}
}

func TestPreMigrationFari4ReferenceCorpusParity(t *testing.T) {
	const (
		wantCorpusSHA256 = "53dbd7cfefd0a187e26bd90a3d570c4b7c7fb07d4f1948cb05deea5fae2fefec"
		wantFari4Source  = "8fb08e3947f346f0c6ec75235fe19907ee579168c7399a07c805ee9816c84883"
		wantFari4Gen     = "3eed24542657d2909b144ec3e19ceb2ca26f70bda29eb26491745bff2f37fd09"
	)
	raw, err := os.ReadFile("testdata/fari4_reference_vectors.json")
	if err != nil {
		t.Fatalf("read testdata/fari4_reference_vectors.json: %v", err)
	}
	sum := sha256.Sum256(raw)
	if got := hex.EncodeToString(sum[:]); got != wantCorpusSHA256 {
		t.Fatalf("testdata/fari4_reference_vectors.json SHA-256 = %s, want pinned %s", got, wantCorpusSHA256)
	}
	var corpus struct {
		SchemaVersion     string `json:"schema_version"`
		Fari4SourceSHA256 string `json:"fari4_source_sha256"`
		Fari4GenSHA256    string `json:"fari4_generated_sha256"`
		AdmitContextItem  []struct {
			SameSession        bool   `json:"same_session"`
			EpochMatch         bool   `json:"epoch_match"`
			IsPinnedCorrection bool   `json:"is_pinned_correction"`
			IsOpenObligation   bool   `json:"is_open_obligation"`
			IsSuperseded       bool   `json:"is_superseded"`
			ItemTokens         uint64 `json:"item_tokens"`
			RemainingBudget    uint64 `json:"remaining_budget"`
			RelevancePPM       uint64 `json:"relevance_ppm"`
			Want               string `json:"want"`
			WantErr            bool   `json:"want_err"`
		} `json:"admit_context_item"`
		UseBudgetedSelector []struct {
			Enabled      bool   `json:"enabled"`
			BudgetTokens uint64 `json:"budget_tokens"`
			Want         bool   `json:"want"`
			WantErr      bool   `json:"want_err"`
		} `json:"use_budgeted_selector"`
	}
	if err := json.Unmarshal(raw, &corpus); err != nil {
		t.Fatalf("unmarshal fari4_reference_vectors.json: %v", err)
	}
	if corpus.SchemaVersion != "fari4_reference_vectors/1" ||
		corpus.Fari4SourceSHA256 != wantFari4Source ||
		corpus.Fari4GenSHA256 != wantFari4Gen {
		t.Fatalf("corpus provenance mismatch: schema=%q src=%s gen=%s", corpus.SchemaVersion, corpus.Fari4SourceSHA256, corpus.Fari4GenSHA256)
	}
	if len(corpus.AdmitContextItem) == 0 || len(corpus.UseBudgetedSelector) == 0 {
		t.Fatalf("empty vector section in fari4_reference_vectors.json")
	}

	for i, v := range corpus.AdmitContextItem {
		in := AdmitInput{
			SameSession: v.SameSession, EpochMatch: v.EpochMatch,
			IsPinnedCorrection: v.IsPinnedCorrection, IsOpenObligation: v.IsOpenObligation,
			IsSuperseded: v.IsSuperseded, ItemTokens: v.ItemTokens,
			RemainingBudget: v.RemainingBudget, RelevancePPM: v.RelevancePPM,
		}
		got, err := AdmitContextItem(in)
		if (err != nil) != v.WantErr || string(got) != v.Want {
			t.Fatalf("admit_context_item[%d] (%+v) = (%q, err=%v), Fari 4 ref = (%q, err=%v)", i, in, got, err, v.Want, v.WantErr)
		}
	}
	for i, v := range corpus.UseBudgetedSelector {
		got, err := UseBudgetedSelector(v.Enabled, v.BudgetTokens)
		if (err != nil) != v.WantErr || got != v.Want {
			t.Fatalf("use_budgeted_selector[%d] (%v,%d) = (%v, err=%v), Fari 4 ref = (%v, err=%v)", i, v.Enabled, v.BudgetTokens, got, err, v.Want, v.WantErr)
		}
	}
}

func TestFariGoPolicyEquivalence(t *testing.T) {
	bools := []bool{false, true}
	itemTokens := []uint64{0, 1, 16, 128, 256, 513}
	budgets := []uint64{0, 1, 16, 128, 256, 512}
	relevances := []uint64{0, 199_999, 200_000, 500_000, 1_000_000}

	// Exhaustive boolean grid (32) x token/budget/relevance boundaries for admit_context_item.
	for _, sameSess := range bools {
		for _, epMatch := range bools {
			for _, pinCorr := range bools {
				for _, openObl := range bools {
					for _, superseded := range bools {
						for _, it := range itemTokens {
							for _, rem := range budgets {
								for _, rel := range relevances {
									in := AdmitInput{
										SameSession:        sameSess,
										EpochMatch:         epMatch,
										IsPinnedCorrection: pinCorr,
										IsOpenObligation:   openObl,
										IsSuperseded:       superseded,
										ItemTokens:         it,
										RemainingBudget:    rem,
										RelevancePPM:       rel,
									}
									got, err := AdmitContextItem(in)
									if err != nil {
										t.Fatalf("AdmitContextItem(%+v) err: %v", in, err)
									}
									want := AdmitContextItemGo(in)
									if got != want {
										t.Fatalf("AdmitContextItem(%+v) = %q, Go ref = %q", in, got, want)
									}
								}
							}
						}
					}
				}
			}
		}
	}

	// Parity for use_budgeted_selector.
	for _, en := range bools {
		for _, b := range budgets {
			got, err := UseBudgetedSelector(en, b)
			if err != nil {
				t.Fatalf("UseBudgetedSelector(%v, %d) err: %v", en, b, err)
			}
			want := UseBudgetedSelectorGo(en, b)
			if got != want {
				t.Fatalf("UseBudgetedSelector(%v, %d) = %v, Go ref = %v", en, b, got, want)
			}
		}
	}

	// Inbound range checks reject out-of-bounds values cleanly.
	if _, err := AdmitContextItem(AdmitInput{
		SameSession:     true,
		EpochMatch:      true,
		ItemTokens:      MaxPolicyTokens + 1,
		RemainingBudget: 256,
		RelevancePPM:    500_000,
	}); err == nil {
		t.Fatalf("expected error for item_tokens > MaxPolicyTokens")
	}
	if _, err := AdmitContextItem(AdmitInput{
		SameSession:     true,
		EpochMatch:      true,
		ItemTokens:      10,
		RemainingBudget: 256,
		RelevancePPM:    MaxRelevancePPM + 1,
	}); err == nil {
		t.Fatalf("expected error for relevance_ppm > MaxRelevancePPM")
	}
}

func TestDeterministicReproducibility(t *testing.T) {
	cases := C3Corpus()
	selectors := []ContextSelector{
		NewSelectorLast5Turns(),
		NewSelectorBudgeted(Budget128),
		NewSelectorBudgeted(Budget256),
		NewSelectorBudgeted(Budget512),
	}

	for _, c := range cases {
		req := BuildCaseRequest(c)

		// Also construct a reversed-order copy of History to prove order-independence.
		revReq := req
		revReq.History = make([]ContextTurn, len(req.History))
		for i := range req.History {
			revReq.History[len(req.History)-1-i] = req.History[i]
		}

		for _, sel := range selectors {
			p1, err := sel.Select(req)
			if err != nil {
				t.Fatalf("%s/%s run1 err: %v", sel.Name(), c.ID, err)
			}
			p2, err := sel.Select(req)
			if err != nil {
				t.Fatalf("%s/%s run2 err: %v", sel.Name(), c.ID, err)
			}
			p3, err := sel.Select(revReq)
			if err != nil {
				t.Fatalf("%s/%s reversed-history err: %v", sel.Name(), c.ID, err)
			}

			if p1.Text != p2.Text || p1.Tokens != p2.Tokens || !slices.Equal(p1.SelectedTurnIDs, p2.SelectedTurnIDs) {
				t.Fatalf("%s/%s non-deterministic repeat selection", sel.Name(), c.ID)
			}
			if p1.Text != p3.Text || p1.Tokens != p3.Tokens || !slices.Equal(p1.SelectedTurnIDs, p3.SelectedTurnIDs) {
				t.Fatalf("%s/%s history-order dependent selection: p1=%v p3=%v", sel.Name(), c.ID, p1.SelectedTurnIDs, p3.SelectedTurnIDs)
			}
			if EstimateTokens(p1.Text) != p1.Tokens {
				t.Fatalf("%s/%s token count drift: pkt.Tokens=%d EstimateTokens=%d", sel.Name(), c.ID, p1.Tokens, EstimateTokens(p1.Text))
			}
		}
	}
}

func TestCrossSessionAndEpochIsolation(t *testing.T) {
	// Build a FactIndex belonging to ANOTHER session and verify C3 rejects it completely.
	otherFacts := memory.NewFactIndex("user_other", "sess_OTHER")
	_ = otherFacts.StageTurnFact("sess_OTHER", 1, "t1", memory.FactWriteRequest{
		QuestionKey: "secret_pin",
		Topic:       "concert",
		Value:       "CANARY_OTHER_SESSION_FACT",
		SourceTurn:  1,
		Status:      memory.FactActive,
	})
	_, _ = otherFacts.AckTurn("sess_OTHER", 1, "t1", false)
	// Also turn it into a latest correction to ensure even pinned corrections cannot cross sessions!
	_ = otherFacts.StageTurnFact("sess_OTHER", 1, "t2", memory.FactWriteRequest{
		QuestionKey: "secret_pin",
		Topic:       "concert",
		Value:       "CANARY_OTHER_SESSION_CORRECTION",
		SourceTurn:  2,
		Status:      memory.FactActive,
	})
	_, _ = otherFacts.AckTurn("sess_OTHER", 1, "t2", false)

	// Build a same-session FactIndex at stale epoch 1 while request is at epoch 2.
	staleFacts := memory.NewFactIndex("user_a", "sess_A")
	_ = staleFacts.StageTurnFact("sess_A", 1, "t1", memory.FactWriteRequest{
		QuestionKey: "venue",
		Topic:       "concert",
		Value:       "STALE_EPOCH_1_VENUE",
		SourceTurn:  1,
		Status:      memory.FactActive,
	})
	_, _ = staleFacts.AckTurn("sess_A", 1, "t1", false)

	history := []ContextTurn{
		{
			TurnID:       "t_other_sess",
			TurnIndex:    4,
			SessionID:    "sess_OTHER",
			Epoch:        2,
			Topic:        "concert",
			QuestionKeys: []string{"venue"},
			UserText:     "Concert venue secret is CANARY_TURN_OTHER_SESS.",
			AdaText:      "Noted CANARY_TURN_OTHER_SESS.",
			Acknowledged: true,
		},
		{
			TurnID:       "t_stale_ep",
			TurnIndex:    5,
			SessionID:    "sess_A",
			Epoch:        1,
			Topic:        "concert",
			QuestionKeys: []string{"venue"},
			UserText:     "Old pre-clear concert venue is STALE_TURN_EPOCH_1.",
			AdaText:      "Noted STALE_TURN_EPOCH_1.",
			Acknowledged: true,
		},
		{
			TurnID:       "t_unacked_draft",
			TurnIndex:    6,
			SessionID:    "sess_A",
			Epoch:        2,
			Topic:        "concert",
			QuestionKeys: []string{"venue"},
			UserText:     "Draft unacked venue is UNACKED_DRAFT_VENUE.",
			AdaText:      "Draft UNACKED_DRAFT_VENUE.",
			Acknowledged: false,
		},
		{
			TurnID:       "t_valid",
			TurnIndex:    7,
			SessionID:    "sess_A",
			Epoch:        2,
			Topic:        "concert",
			QuestionKeys: []string{"venue"},
			UserText:     "Current concert venue is AlderHall.",
			AdaText:      "Confirmed AlderHall.",
			Acknowledged: true,
		},
	}

	for _, facts := range []*memory.FactIndex{otherFacts, staleFacts} {
		req := SelectionRequest{
			SessionID:        "sess_A",
			Epoch:            2,
			CurrentTurnIndex: 8,
			Query:            "What is the concert venue and secret pin?",
			Topic:            "concert",
			History:          history,
			Facts:            facts,
		}
		for _, sel := range []ContextSelector{NewSelectorLast5Turns(), NewSelectorBudgeted(Budget128), NewSelectorBudgeted(Budget256), NewSelectorBudgeted(Budget512)} {
			pkt, err := sel.Select(req)
			if err != nil {
				t.Fatalf("%s err: %v", sel.Name(), err)
			}
			for _, forbidden := range []string{
				"CANARY_OTHER_SESSION_FACT",
				"CANARY_OTHER_SESSION_CORRECTION",
				"STALE_EPOCH_1_VENUE",
				"CANARY_TURN_OTHER_SESS",
				"STALE_TURN_EPOCH_1",
				"UNACKED_DRAFT_VENUE",
			} {
				if strings.Contains(pkt.Text, forbidden) {
					t.Fatalf("%s leaked forbidden token %q in packet:\n%s", sel.Name(), forbidden, pkt.Text)
				}
			}
			if !strings.Contains(pkt.Text, "AlderHall") {
				t.Fatalf("%s missed valid current-session turn AlderHall", sel.Name())
			}
			if len(pkt.SelectedTurnIDs) != 1 || pkt.SelectedTurnIDs[0] != "t_valid" {
				t.Fatalf("%s selected unexpected turn IDs: %v", sel.Name(), pkt.SelectedTurnIDs)
			}
		}
	}
}

func TestSupersededFactAndTurnIsolation(t *testing.T) {
	idx := memory.NewFactIndex("u1", "sess_sup")
	// Turn 1: initial fact (will be superseded).
	_ = idx.StageTurnFact("sess_sup", 1, "t1", memory.FactWriteRequest{
		QuestionKey: "rehearsal_time",
		Topic:       "rehearsal",
		Value:       "0900AM_OLD",
		SourceTurn:  1,
		Status:      memory.FactActive,
	})
	_, _ = idx.AckTurn("sess_sup", 1, "t1", false)

	// Turn 2: corrected fact (supersedes Turn 1).
	_ = idx.StageTurnFact("sess_sup", 1, "t2", memory.FactWriteRequest{
		QuestionKey: "rehearsal_time",
		Topic:       "rehearsal",
		Value:       "1430PM_FINAL",
		SourceTurn:  2,
		Status:      memory.FactActive,
	})
	_, _ = idx.AckTurn("sess_sup", 1, "t2", false)

	// B2 PlanDAG with one invalidated constraint and one active constraint.
	dag := plan.NewPlanDAG(true)
	_ = dag.AddNode(plan.Node{ID: "c_old", Kind: plan.KindConstraint, Revision: 1, Payload: "INVALIDATED_OLD_RULE"})
	_ = dag.AddNode(plan.Node{ID: "c_cur", Kind: plan.KindConstraint, Revision: 1, Payload: "ACTIVE_CONCISE_RULE"})
	_, _ = dag.ApplyRevision([]string{"c_old"}, 2)

	req := SelectionRequest{
		SessionID:        "sess_sup",
		Epoch:            1,
		CurrentTurnIndex: 8,
		Query:            "What rehearsal time is set now?",
		Topic:            "rehearsal",
		Facts:            idx,
		PlanDAG:          dag,
		History: []ContextTurn{
			{
				TurnID:       "t1_old",
				TurnIndex:    1,
				SessionID:    "sess_sup",
				Epoch:        1,
				Topic:        "rehearsal",
				QuestionKeys: []string{"rehearsal_time"},
				UserText:     "Set rehearsal time to 0900AM_OLD.",
				AdaText:      "Noted 0900AM_OLD.",
				Acknowledged: true,
			},
			{
				TurnID:       "t2_new",
				TurnIndex:    2,
				SessionID:    "sess_sup",
				Epoch:        1,
				Topic:        "rehearsal",
				QuestionKeys: []string{"rehearsal_time"},
				UserText:     "Change rehearsal time to 1430PM_FINAL.",
				AdaText:      "Updated rehearsal time to 1430PM_FINAL.",
				Acknowledged: true,
			},
		},
	}

	for _, budget := range []int{Budget128, Budget256, Budget512} {
		pkt, err := NewSelectorBudgeted(budget).Select(req)
		if err != nil {
			t.Fatalf("budget %d err: %v", budget, err)
		}
		if strings.Contains(pkt.Text, "0900AM_OLD") {
			t.Fatalf("budget %d leaked superseded value 0900AM_OLD:\n%s", budget, pkt.Text)
		}
		if strings.Contains(pkt.Text, "INVALIDATED_OLD_RULE") {
			t.Fatalf("budget %d leaked invalidated B2 constraint:\n%s", budget, pkt.Text)
		}
		if slices.Contains(pkt.SelectedTurnIDs, "t1_old") {
			t.Fatalf("budget %d admitted superseded turn t1_old", budget)
		}
		if !strings.Contains(pkt.Text, "1430PM_FINAL") {
			t.Fatalf("budget %d missing latest correction 1430PM_FINAL", budget)
		}
		if !strings.Contains(pkt.Text, "ACTIVE_CONCISE_RULE") {
			t.Fatalf("budget %d missing active B2 constraint", budget)
		}
	}
}

func TestPinningLatestCorrectionsAndOpenObligations(t *testing.T) {
	idx := memory.NewFactIndex("u_pin", "sess_pin")
	// Initial + correction on an unrelated topic key (low lexical overlap with query),
	// plus an open obligation — both MUST still be pinned via Fari AdmitPinned!
	_ = idx.StageTurnFact("sess_pin", 1, "t1", memory.FactWriteRequest{
		QuestionKey: "parking_lot",
		Topic:       "parking",
		Value:       "LotNorth",
		SourceTurn:  1,
		Status:      memory.FactActive,
	})
	_, _ = idx.AckTurn("sess_pin", 1, "t1", false)
	_ = idx.StageTurnFact("sess_pin", 1, "t2", memory.FactWriteRequest{
		QuestionKey: "parking_lot",
		Topic:       "parking",
		Value:       "LotWestGarage",
		SourceTurn:  2,
		Status:      memory.FactActive,
	})
	_, _ = idx.AckTurn("sess_pin", 1, "t2", false)
	_ = idx.StageTurnFact("sess_pin", 1, "t3", memory.FactWriteRequest{
		QuestionKey: "stage_chair_count",
		Topic:       "stage",
		SourceTurn:  3,
		Status:      memory.FactUnanswered,
	})
	_, _ = idx.AckTurn("sess_pin", 1, "t3", false)

	req := SelectionRequest{
		SessionID:        "sess_pin",
		Epoch:            1,
		CurrentTurnIndex: 10,
		Query:            "How should we pace the encore applause?",
		Topic:            "encore",
		Facts:            idx,
		History: []ContextTurn{
			{
				TurnID:       "t9_encore",
				TurnIndex:    9,
				SessionID:    "sess_pin",
				Epoch:        1,
				Topic:        "encore",
				UserText:     "Keep the encore pause brief before returning to the stage.",
				AdaText:      "Understood, brief pause before the encore.",
				Acknowledged: true,
			},
		},
	}

	pkt, err := NewSelectorBudgeted(Budget128).Select(req)
	if err != nil {
		t.Fatalf("select err: %v", err)
	}
	if !strings.Contains(pkt.Text, "LotWestGarage") {
		t.Fatalf("expected pinned latest correction LotWestGarage even with low lexical overlap:\n%s", pkt.Text)
	}
	if !strings.Contains(pkt.Text, "stage_chair_count") {
		t.Fatalf("expected pinned open obligation stage_chair_count even with low lexical overlap:\n%s", pkt.Text)
	}
	if strings.Contains(pkt.Text, "LotNorth") {
		t.Fatalf("superseded LotNorth must not appear")
	}
	if len(pkt.PinnedFacts) < 2 {
		t.Fatalf("expected >= 2 pinned facts (correction + obligation), got %d", len(pkt.PinnedFacts))
	}
}

func TestTokenBudgetHardCapEnforcement(t *testing.T) {
	cases := C3Corpus()
	req := BuildCaseRequest(cases[15]) // dense multi-constraint + supporting detail case

	for _, budget := range []int{16, 32, 64, Budget128, Budget256, Budget512} {
		pkt, err := NewSelectorBudgeted(budget).Select(req)
		if err != nil {
			t.Fatalf("budget %d err: %v", budget, err)
		}
		if pkt.Tokens > budget {
			t.Fatalf("budget %d violated hard cap: pkt.Tokens=%d", budget, pkt.Tokens)
		}
		if est := EstimateTokens(pkt.Text); est != pkt.Tokens {
			t.Fatalf("budget %d EstimateTokens mismatch: est=%d pkt.Tokens=%d", budget, est, pkt.Tokens)
		}
	}
}

func TestLast5TurnsFallbackParity(t *testing.T) {
	c := C3Corpus()[0]
	req := BuildCaseRequest(c)

	basePkt, err := NewSelectorLast5Turns().Select(req)
	if err != nil {
		t.Fatalf("baseline select err: %v", err)
	}
	fbPkt, err := Last5TurnsFallback().Select(req)
	if err != nil {
		t.Fatalf("fallback select err: %v", err)
	}
	disabledPkt, err := (&SelectorBudgeted{Budget: Budget256, Enabled: false}).Select(req)
	if err != nil {
		t.Fatalf("disabled budgeted select err: %v", err)
	}
	zeroBudgetPkt, err := (&SelectorBudgeted{Budget: 0, Enabled: true}).Select(req)
	if err != nil {
		t.Fatalf("zero-budget select err: %v", err)
	}

	for name, pkt := range map[string]ContextPacket{
		"Last5TurnsFallback": fbPkt,
		"DisabledBudgeted":   disabledPkt,
		"ZeroBudget":         zeroBudgetPkt,
	} {
		if pkt.Text != basePkt.Text || pkt.Tokens != basePkt.Tokens || !slices.Equal(pkt.SelectedTurnIDs, basePkt.SelectedTurnIDs) {
			t.Fatalf("%s diverged from SelectorLast5Turns", name)
		}
		if !strings.Contains(pkt.Text, "open_topic_suppressed=true") {
			t.Fatalf("%s lost F1 question guard", name)
		}
		if len(pkt.SelectedTurnIDs) > f1.MaxAcknowledgedHistory {
			t.Fatalf("%s selected %d turns > %d", name, len(pkt.SelectedTurnIDs), f1.MaxAcknowledgedHistory)
		}
	}
}

func TestRunC3AndArtifactRedaction(t *testing.T) {
	corpus := C3Corpus()
	if len(corpus) != 30 {
		t.Fatalf("expected 30 delayed-reference turns in C3Corpus, got %d", len(corpus))
	}

	res, art, err := RunC3(42, "test-rev-c3")
	if err != nil {
		t.Fatalf("RunC3 err: %v", err)
	}

	t.Logf("C3 Calibration: frozen=%s (%d tokens) reason=%s", res.Calibration.FrozenArm, res.Calibration.FrozenBudgetTokens, res.Calibration.SelectionReason)
	t.Logf("C3 Baseline (%s): mean_tok=%.1f med_tok=%.1f recall=%d/%d crossed=%d stale=%d repeats=%d ttft_p50=%.1fms sel_p50=%.1fus",
		res.Baseline.Arm, res.Baseline.MeanInputTokens, res.Baseline.MedianInputTokens,
		res.Baseline.CorrectRecall, res.Baseline.TurnCount,
		res.Baseline.CrossedSessions, res.Baseline.StaleAnswers, res.Baseline.RepeatedQuestions,
		res.Baseline.ModeledTTFTMedianMS, res.Baseline.SelectorLatencyMedUS)
	for _, arm := range res.TokenBudgetCurve {
		t.Logf("C3 Arm %-10s (cap=%d): mean_tok=%.1f med_tok=%.1f max_tok=%d red=%.1f%% recall=%d/%d crossed=%d stale=%d repeats=%d ttft_p50=%.1fms sel_p50=%.1fus",
			arm.Arm, arm.BudgetTokens, arm.MeanInputTokens, arm.MedianInputTokens, arm.MaxInputTokens,
			arm.TokenReductionPct, arm.CorrectRecall, arm.TurnCount,
			arm.CrossedSessions, arm.StaleAnswers, arm.RepeatedQuestions,
			arm.ModeledTTFTMedianMS, arm.SelectorLatencyMedUS)
	}
	t.Logf("C3 Decision=%s GatePassed=%v Reasons=%v", res.Decision, res.GatePassed, res.GateReasons)

	if !res.GatePassed || res.Decision != replay.DecisionAdvance {
		t.Fatalf("expected C3 gate advance, got decision=%s reasons=%v", res.Decision, res.GateReasons)
	}
	if !res.DeterministicVerified {
		t.Fatalf("expected DeterministicVerified=true")
	}
	if !res.FallbackVerified {
		t.Fatalf("expected FallbackVerified=true")
	}
	if res.FrozenBudgetTokens != Budget256 {
		t.Fatalf("expected calibration to freeze Budget256, got %d", res.FrozenBudgetTokens)
	}
	if res.FrozenSummary.TokenReductionPct < C3MinTokenReductionPct {
		t.Fatalf("expected token reduction >= %.1f%%, got %.1f%%", C3MinTokenReductionPct, res.FrozenSummary.TokenReductionPct)
	}
	if res.FrozenSummary.CorrectRecall < res.Baseline.CorrectRecall {
		t.Fatalf("expected recall >= baseline (%d), got %d", res.Baseline.CorrectRecall, res.FrozenSummary.CorrectRecall)
	}
	if res.FrozenSummary.CorrectRecall != 30 {
		t.Fatalf("expected 30/30 recall on frozen budget_256, got %d/30", res.FrozenSummary.CorrectRecall)
	}
	for _, arm := range res.TokenBudgetCurve {
		if arm.CrossedSessions != 0 {
			t.Fatalf("arm %s had %d crossed sessions", arm.Arm, arm.CrossedSessions)
		}
		if arm.StaleAnswers != 0 {
			t.Fatalf("arm %s had %d stale answers", arm.Arm, arm.StaleAnswers)
		}
		if arm.RepeatedQuestions > res.Baseline.RepeatedQuestions {
			t.Fatalf("arm %s increased repeated questions: %d > %d", arm.Arm, arm.RepeatedQuestions, res.Baseline.RepeatedQuestions)
		}
		if arm.BudgetCapViolations != 0 {
			t.Fatalf("arm %s had %d budget cap violations", arm.Arm, arm.BudgetCapViolations)
		}
	}

	// Verify NextEligibleIDs exports C4, D4, E4.
	for _, wantNext := range []string{"C4", "D4", "E4"} {
		if !slices.Contains(art.Summary.NextEligibleIDs, wantNext) {
			t.Fatalf("expected %q in NextEligibleIDs, got %v", wantNext, art.Summary.NextEligibleIDs)
		}
	}

	// Verify strict replay artifact write + readback + redaction checks.
	outDir := t.TempDir()
	if err := replay.WriteArtifactDir(outDir, art); err != nil {
		t.Fatalf("WriteArtifactDir redaction/write failed: %v", err)
	}
	loaded, err := replay.ReadArtifactDir(outDir)
	if err != nil {
		t.Fatalf("ReadArtifactDir failed: %v", err)
	}
	if len(loaded.Rows) != 30*4 {
		t.Fatalf("expected 120 trial rows (30 turns x 4 arms), got %d", len(loaded.Rows))
	}
	if loaded.Summary.Decision != replay.DecisionAdvance {
		t.Fatalf("loaded summary decision=%q, want %q", loaded.Summary.Decision, replay.DecisionAdvance)
	}
}

func TestFari5C3BoundaryInvalidAndRecordedParity(t *testing.T) {
	// 1. Pre-migration Fari 4 recorded golden vectors at exact boundaries and ceilings.
	vectors := []struct {
		name string
		in   AdmitInput
		want AdmitDecision
	}{
		{
			name: "cross_session_rejects_pinned",
			in:   AdmitInput{SameSession: false, EpochMatch: true, IsPinnedCorrection: true, ItemTokens: 1, RemainingBudget: 256, RelevancePPM: MaxRelevancePPM},
			want: AdmitReject,
		},
		{
			name: "stale_epoch_rejects_open_obligation",
			in:   AdmitInput{SameSession: true, EpochMatch: false, IsOpenObligation: true, ItemTokens: 1, RemainingBudget: 256, RelevancePPM: MaxRelevancePPM},
			want: AdmitReject,
		},
		{
			name: "superseded_rejects_pinned_and_relevant",
			in:   AdmitInput{SameSession: true, EpochMatch: true, IsPinnedCorrection: true, IsOpenObligation: true, IsSuperseded: true, ItemTokens: 1, RemainingBudget: 256, RelevancePPM: MaxRelevancePPM},
			want: AdmitReject,
		},
		{
			name: "zero_tokens_rejected",
			in:   AdmitInput{SameSession: true, EpochMatch: true, IsPinnedCorrection: true, ItemTokens: 0, RemainingBudget: 256, RelevancePPM: MaxRelevancePPM},
			want: AdmitReject,
		},
		{
			name: "over_budget_by_one_rejected",
			in:   AdmitInput{SameSession: true, EpochMatch: true, IsPinnedCorrection: true, ItemTokens: 257, RemainingBudget: 256, RelevancePPM: MaxRelevancePPM},
			want: AdmitReject,
		},
		{
			name: "pinned_correction_admits_at_zero_relevance",
			in:   AdmitInput{SameSession: true, EpochMatch: true, IsPinnedCorrection: true, ItemTokens: 256, RemainingBudget: 256, RelevancePPM: 0},
			want: AdmitPinned,
		},
		{
			name: "open_obligation_admits_at_zero_relevance",
			in:   AdmitInput{SameSession: true, EpochMatch: true, IsOpenObligation: true, ItemTokens: MaxPolicyTokens, RemainingBudget: MaxPolicyTokens, RelevancePPM: 0},
			want: AdmitPinned,
		},
		{
			name: "relevance_exact_floor_admits_relevant",
			in:   AdmitInput{SameSession: true, EpochMatch: true, ItemTokens: 10, RemainingBudget: 10, RelevancePPM: MinRelevancePPM},
			want: AdmitRelevant,
		},
		{
			name: "relevance_one_below_floor_rejects",
			in:   AdmitInput{SameSession: true, EpochMatch: true, ItemTokens: 10, RemainingBudget: 10, RelevancePPM: MinRelevancePPM - 1},
			want: AdmitReject,
		},
		{
			name: "relevance_max_ceiling_admits_relevant",
			in:   AdmitInput{SameSession: true, EpochMatch: true, ItemTokens: MaxPolicyTokens, RemainingBudget: MaxPolicyTokens, RelevancePPM: MaxRelevancePPM},
			want: AdmitRelevant,
		},
	}
	for _, v := range vectors {
		got, err := AdmitContextItem(v.in)
		if err != nil {
			t.Fatalf("vector %s unexpected err: %v", v.name, err)
		}
		if got != v.want {
			t.Fatalf("vector %s: got %q, want %q", v.name, got, v.want)
		}
		if goRef := AdmitContextItemGo(v.in); got != goRef {
			t.Fatalf("vector %s: Fari=%q Go=%q", v.name, got, goRef)
		}
	}

	if got, err := UseBudgetedSelector(true, MaxPolicyTokens); err != nil || !got {
		t.Fatalf("UseBudgetedSelector(true, MaxPolicyTokens) = (%v, %v), want (true, nil)", got, err)
	}
	if got, err := UseBudgetedSelector(true, 0); err != nil || got {
		t.Fatalf("UseBudgetedSelector(true, 0) = (%v, %v), want (false, nil)", got, err)
	}

	// 2. Out-of-bounds invalid inputs on EVERY bounded argument (including false-flag inputs)
	// must fail closed with a non-nil error.
	invalidAdmit := []AdmitInput{
		{SameSession: true, EpochMatch: true, ItemTokens: MaxPolicyTokens + 1, RemainingBudget: 256, RelevancePPM: 500_000},
		{SameSession: false, EpochMatch: false, ItemTokens: MaxPolicyTokens + 1, RemainingBudget: 0, RelevancePPM: 0},
		{SameSession: true, EpochMatch: true, ItemTokens: 10, RemainingBudget: MaxPolicyTokens + 1, RelevancePPM: 500_000},
		{SameSession: false, EpochMatch: false, ItemTokens: 10, RemainingBudget: MaxPolicyTokens + 1, RelevancePPM: 0},
		{SameSession: true, EpochMatch: true, ItemTokens: 10, RemainingBudget: 256, RelevancePPM: MaxRelevancePPM + 1},
		{SameSession: false, EpochMatch: false, ItemTokens: 10, RemainingBudget: 0, RelevancePPM: MaxRelevancePPM + 1},
		{SameSession: true, EpochMatch: true, ItemTokens: math.MaxUint64, RemainingBudget: 256, RelevancePPM: 0},
	}
	for i, in := range invalidAdmit {
		got, err := AdmitContextItem(in)
		if err == nil || got != AdmitReject {
			t.Fatalf("invalidAdmit[%d] (%+v) = (%q, %v), want (reject, non-nil err)", i, in, got, err)
		}
	}
	for _, tc := range []struct {
		en  bool
		bud uint64
	}{
		{true, MaxPolicyTokens + 1},
		{false, MaxPolicyTokens + 1},
		{true, math.MaxUint64},
	} {
		got, err := UseBudgetedSelector(tc.en, tc.bud)
		if err == nil || got {
			t.Fatalf("UseBudgetedSelector(%v, %d) = (%v, %v), want (false, non-nil err)", tc.en, tc.bud, got, err)
		}
	}

	// 3. Seeded randomized parity across valid and out-of-range inputs.
	rng := rand.New(rand.NewSource(20261224))
	pickTok := func() uint64 {
		switch rng.Intn(7) {
		case 0:
			return 0
		case 1:
			return 1
		case 2:
			return 256
		case 3:
			return MaxPolicyTokens
		case 4:
			return MaxPolicyTokens + 1
		default:
			return uint64(rng.Intn(1024))
		}
	}
	pickRel := func() uint64 {
		switch rng.Intn(7) {
		case 0:
			return 0
		case 1:
			return MinRelevancePPM - 1
		case 2:
			return MinRelevancePPM
		case 3:
			return MaxRelevancePPM
		case 4:
			return MaxRelevancePPM + 1
		default:
			return uint64(rng.Intn(int(MaxRelevancePPM) + 1))
		}
	}
	for i := 0; i < 2000; i++ {
		in := AdmitInput{
			SameSession:        rng.Intn(2) == 1,
			EpochMatch:         rng.Intn(2) == 1,
			IsPinnedCorrection: rng.Intn(2) == 1,
			IsOpenObligation:   rng.Intn(2) == 1,
			IsSuperseded:       rng.Intn(2) == 1,
			ItemTokens:         pickTok(),
			RemainingBudget:    pickTok(),
			RelevancePPM:       pickRel(),
		}
		wantErr := in.ItemTokens > MaxPolicyTokens || in.RemainingBudget > MaxPolicyTokens || in.RelevancePPM > MaxRelevancePPM
		got, err := AdmitContextItem(in)
		if wantErr {
			if err == nil || got != AdmitReject {
				t.Fatalf("rand[%d] AdmitContextItem(%+v) = (%q, %v), want (reject, err)", i, in, got, err)
			}
		} else if err != nil || got != AdmitContextItemGo(in) {
			t.Fatalf("rand[%d] AdmitContextItem(%+v) = (%q, %v), Go=%q", i, in, got, err, AdmitContextItemGo(in))
		}

		en, bud := rng.Intn(2) == 1, pickTok()
		bgot, berr := UseBudgetedSelector(en, bud)
		if bud > MaxPolicyTokens {
			if berr == nil || bgot {
				t.Fatalf("rand[%d] UseBudgetedSelector(%v,%d) = (%v, %v), want (false, err)", i, en, bud, bgot, berr)
			}
		} else if berr != nil || bgot != UseBudgetedSelectorGo(en, bud) {
			t.Fatalf("rand[%d] UseBudgetedSelector(%v,%d) = (%v, %v), Go=%v", i, en, bud, bgot, berr, UseBudgetedSelectorGo(en, bud))
		}
	}
}
