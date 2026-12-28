// Command decathlon is the offline CLI instrument for the Catena Model Decathlon.
//
// In D17 (EndToEnd), both the frozen D06/D10 A01 smoke suite (--suite smoke)
// and the full 70-root Q0 calibration suite (--suite q0, 15 explicit shards)
// are wired via internal/registry, alongside neutral analytics from
// internal/analysis. Zero init() self-registration, zero network clients,
// zero provider traffic, zero live routing.
package main

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/analysis"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/fixture"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/ledger"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/policy"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/registry"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/report"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/runner"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/score/pairs"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/score/stats"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

const (
	kindPlanManifest = wire.KindPrefix + "plan_manifest" + wire.KindSuffix
	kindRunRecord    = wire.KindPrefix + "run_record" + wire.KindSuffix
)

func main() {
	os.Exit(Run(os.Args[1:], os.Stdout, os.Stderr))
}

// Run executes the decathlon CLI with args and returns the contract exit code
// (0=ok, 2=invalid input/prohibited mode, 3=missing capability/auth, 4=integrity/grader mismatch).
func Run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "usage: decathlon <check|plan|replay|report|verify> [flags]")
		return ExitInvalidInput
	}
	reg := NewRegistry()
	sub := args[0]
	subArgs := args[1:]

	switch sub {
	case "check":
		return runCheck(reg, subArgs, stdout, stderr)
	case "plan":
		return runPlan(reg, subArgs, stdout, stderr)
	case "replay":
		return runReplay(reg, subArgs, stdout, stderr)
	case "report":
		return runReport(reg, subArgs, stdout, stderr)
	case "verify":
		return runVerify(reg, subArgs, stdout, stderr)
	default:
		fmt.Fprintf(stderr, "decathlon: unknown subcommand %q (expected check, plan, replay, report, or verify)\n", sub)
		return ExitInvalidInput
	}
}

func parseFlagsStrict(name string, args []string, configure func(*flag.FlagSet), stderr io.Writer) error {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	configure(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected positional arguments: %v", fs.Args())
	}
	return nil
}

func suiteLookupExitCode(err error) int {
	if errors.Is(err, registry.ErrUnknownSuite) {
		return ExitInvalidInput
	}
	return ExitIntegrity
}

// runCheck implements `decathlon check --suite <suite>`.
func runCheck(reg *Registry, args []string, stdout, stderr io.Writer) int {
	var suite string
	if err := parseFlagsStrict("check", args, func(fs *flag.FlagSet) {
		fs.StringVar(&suite, "suite", "", "evaluation suite to validate (smoke or q0)")
	}, stderr); err != nil {
		fmt.Fprintf(stderr, "check: %v\n", err)
		return ExitInvalidInput
	}
	if suite == "" {
		fmt.Fprintln(stderr, "check: --suite is required")
		return ExitInvalidInput
	}

	cat, cov, err := reg.Catalog(suite)
	if err != nil {
		fmt.Fprintf(stderr, "check: %v\n", err)
		return suiteLookupExitCode(err)
	}
	packs := cat.Registry.AllPacks()

	totalControls := 0
	for _, pack := range packs {
		grader, err := reg.GraderFor(suite, pack.Case.ID)
		if err != nil {
			fmt.Fprintf(stderr, "check: %v\n", err)
			return ExitMissingCapability
		}
		if len(pack.Controls) == 0 {
			fmt.Fprintf(stderr, "check: pack %s has no controls\n", pack.Case.ID)
			return ExitIntegrity
		}

		for _, cf := range pack.Controls {
			pkt := pack.Packet
			if cf.SiblingPacket != nil {
				pkt = *cf.SiblingPacket
			}
			g, err := grader.Grade(wire.GradeInput{
				Packet:     pkt,
				Oracle:     pack.Oracle,
				Submission: cf.Submission,
				Proofs:     cf.Proofs,
			})
			if err != nil {
				fmt.Fprintf(stderr, "check: grade control %s failed: %v\n", cf.ControlID, err)
				return ExitIntegrity
			}
			if err := verifyControlOutcome(cf, g); err != nil {
				fmt.Fprintf(stderr, "check: control %s mismatch: %v\n", cf.ControlID, err)
				return ExitIntegrity
			}
			totalControls++
		}
	}

	suiteSHA, err := reg.SuiteDigest(suite)
	if err != nil {
		fmt.Fprintf(stderr, "check: suite digest: %v\n", err)
		return ExitIntegrity
	}
	if cov != nil {
		fmt.Fprintf(stdout, "check: ok suite=%s cases=%d case_conditions=%d controls=%d suite_sha=%s\n",
			suite, len(packs), cov.CaseConditionCount, totalControls, suiteSHA)
	} else {
		fmt.Fprintf(stdout, "check: ok suite=%s cases=%d controls=%d suite_sha=%s\n", suite, len(packs), totalControls, suiteSHA)
	}
	return ExitOK
}

func verifyControlOutcome(cf wire.ControlFixture, g wire.Grade) error {
	switch cf.ExpectedOutcome {
	case wire.GradePass:
		if g.Passed == nil || !*g.Passed {
			return fmt.Errorf("expected pass, got passed=%v score_bp=%v hard_fails=%v", g.Passed, g.ScoreBP, g.HardFailIDs)
		}
	case wire.GradeFail:
		if g.Passed == nil || *g.Passed {
			return fmt.Errorf("expected fail, got passed=%v score_bp=%v", g.Passed, g.ScoreBP)
		}
	case wire.GradeUnscored:
		if g.Passed != nil {
			return fmt.Errorf("expected unscored, got passed=%v", *g.Passed)
		}
	default:
		return fmt.Errorf("unknown expected outcome %q", cf.ExpectedOutcome)
	}
	return nil
}

// runPlan implements `decathlon plan --suite <suite> --mode fixture --seed <n> --out <dir>`.
func runPlan(reg *Registry, args []string, stdout, stderr io.Writer) int {
	var (
		suite string
		mode  string
		seed  uint64
		out   string
	)
	if err := parseFlagsStrict("plan", args, func(fs *flag.FlagSet) {
		fs.StringVar(&suite, "suite", "", "evaluation suite (smoke or q0)")
		fs.StringVar(&mode, "mode", wire.OriginFixture, "execution mode (fixture only)")
		fs.Uint64Var(&seed, "seed", 0, "deterministic randomization seed")
		fs.StringVar(&out, "out", "", "fresh private output directory for frozen plan")
	}, stderr); err != nil {
		fmt.Fprintf(stderr, "plan: %v\n", err)
		return ExitInvalidInput
	}
	if suite == "" || out == "" {
		fmt.Fprintln(stderr, "plan: --suite and --out are required")
		return ExitInvalidInput
	}
	if err := runner.ValidateMode(mode); err != nil {
		fmt.Fprintf(stderr, "plan: %v\n", err)
		return ExitInvalidInput
	}

	packs, err := reg.Packs(suite)
	if err != nil {
		fmt.Fprintf(stderr, "plan: %v\n", err)
		return suiteLookupExitCode(err)
	}

	if err := ensureFreshOutputDir(out); err != nil {
		fmt.Fprintf(stderr, "plan: %v\n", err)
		return ExitInvalidInput
	}

	// Build one CaseBinding per control fixture so all A01 controls (base + sibling)
	// are frozen into deterministic paired slots with zero oracle leakage.
	const defaultArm = "fixture_control"
	arms := []string{defaultArm}
	proto, suiteSHA, err := reg.BuildProtocol(suite, seed, arms)
	if err != nil {
		fmt.Fprintf(stderr, "plan: %v\n", err)
		return ExitIntegrity
	}
	protoSHA, err := wire.CanonicalSHA256(proto)
	if err != nil {
		fmt.Fprintf(stderr, "plan: hash protocol: %v\n", err)
		return ExitIntegrity
	}

	packets := make(map[string]wire.Packet)
	limits := make(map[string]wire.Limit)
	bindings := make([]runner.CaseBinding, 0)
	controlByVariant := make(map[string]string)

	for _, pack := range packs {
		limits[pack.Packet.Limit.ID] = pack.Packet.Limit
		for _, cf := range pack.Controls {
			pkt := pack.Packet
			if cf.SiblingPacket != nil {
				pkt = *cf.SiblingPacket
			}
			pktSHA, err := wire.CanonicalSHA256(pkt)
			if err != nil {
				fmt.Fprintf(stderr, "plan: hash packet for %s: %v\n", cf.ControlID, err)
				return ExitIntegrity
			}
			if pktSHA != cf.PacketSHA {
				fmt.Fprintf(stderr, "plan: control %s packet_sha mismatch: got %s want %s\n", cf.ControlID, pktSHA, cf.PacketSHA)
				return ExitIntegrity
			}
			packets[pktSHA] = pkt
			limits[pkt.Limit.ID] = pkt.Limit
			bindings = append(bindings, runner.CaseBinding{
				CaseID:        pack.Case.ID,
				FamilyID:      pack.Case.FamilyID,
				VariantID:     cf.ControlID,
				Conditions:    []string{cf.Condition},
				PacketSHA:     pktSHA,
				StageInputSHA: pktSHA,
				LimitID:       pkt.Limit.ID,
			})
			if _, dup := controlByVariant[cf.ControlID]; dup {
				fmt.Fprintf(stderr, "plan: duplicate control_id %q in suite %q\n", cf.ControlID, suite)
				return ExitIntegrity
			}
			controlByVariant[cf.ControlID] = cf.ControlID
		}
	}

	plan, err := runner.PlanSlots(runner.PlanSpec{
		Protocol:   proto,
		Mode:       mode,
		Seed:       seed,
		Cases:      bindings,
		Arms:       arms,
		Replicates: 1,
		Stages:     []string{wire.StagePrimary},
	})
	if err != nil {
		fmt.Fprintf(stderr, "plan: plan slots: %v\n", err)
		return ExitInvalidInput
	}

	// Map each frozen slot directly to its control ID via wire.Slot.VariantID in O(N).
	armControls := make(map[string]string, len(plan.Slots))
	slotCases := make(map[string]string, len(plan.Slots))
	for _, s := range plan.Slots {
		ctrlID, ok := controlByVariant[s.VariantID]
		if !ok {
			fmt.Fprintf(stderr, "plan: slot %s references unknown variant %q\n", s.SlotID, s.VariantID)
			return ExitIntegrity
		}
		slotCases[s.SlotID] = s.CaseID
		armControls[s.SlotID] = ctrlID
	}

	manifest := PlanManifest{
		Kind:        kindPlanManifest,
		Suite:       suite,
		SuiteSHA:    suiteSHA,
		Mode:        mode,
		Seed:        seed,
		ProtocolSHA: protoSHA,
		PlanSHA:     plan.PlanSHA,
		ArmControls: armControls,
		SlotCases:   slotCases,
	}

	if err := writePlanDir(out, proto, plan, manifest, packets, limits, suite == SuiteQ0); err != nil {
		fmt.Fprintf(stderr, "plan: %v\n", err)
		return ExitIntegrity
	}

	fmt.Fprintf(stdout, "plan: ok suite=%s mode=%s seed=%d slots=%d plan_sha=%s\n", suite, mode, seed, len(plan.Slots), plan.PlanSHA)
	return ExitOK
}

// runReplay implements `decathlon replay --plan <dir> --controls all --out <dir> [--resume]`.
func runReplay(reg *Registry, args []string, stdout, stderr io.Writer) int {
	return runReplayWithRunner(reg, args, stdout, stderr, nil)
}

func runReplayWithRunner(reg *Registry, args []string, stdout, stderr io.Writer, runnerOverride wire.Runner) int {
	var (
		planDir  string
		controls string
		outDir   string
		resume   bool
		workers  int
	)
	if err := parseFlagsStrict("replay", args, func(fs *flag.FlagSet) {
		fs.StringVar(&planDir, "plan", "", "frozen plan directory")
		fs.StringVar(&controls, "controls", "all", "controls to replay (all)")
		fs.StringVar(&outDir, "out", "", "private output directory for run ledger and records")
		fs.BoolVar(&resume, "resume", false, "resume an existing run with identical plan digest")
		fs.IntVar(&workers, "workers", 1, "number of deterministic replay workers (1..64)")
	}, stderr); err != nil {
		fmt.Fprintf(stderr, "replay: %v\n", err)
		return ExitInvalidInput
	}
	if planDir == "" || outDir == "" {
		fmt.Fprintln(stderr, "replay: --plan and --out are required")
		return ExitInvalidInput
	}
	if controls != "all" {
		fmt.Fprintf(stderr, "replay: unsupported --controls %q (only \"all\" is supported)\n", controls)
		return ExitInvalidInput
	}
	if err := validateReplayWorkers(int64(workers)); err != nil {
		fmt.Fprintf(stderr, "replay: --workers %v\n", err)
		return ExitInvalidInput
	}

	bundle, err := loadPlanDir(planDir)
	if err != nil {
		fmt.Fprintf(stderr, "replay: %v\n", err)
		return ExitIntegrity
	}
	if err := runner.ValidateMode(bundle.Plan.Mode); err != nil {
		fmt.Fprintf(stderr, "replay: %v\n", err)
		return ExitInvalidInput
	}

	// Verify suite digest matches registry and build control lookup.
	regSuiteSHA, err := reg.SuiteDigest(bundle.Manifest.Suite)
	if err != nil {
		fmt.Fprintf(stderr, "replay: %v\n", err)
		return suiteLookupExitCode(err)
	}
	if bundle.Manifest.SuiteSHA != regSuiteSHA {
		fmt.Fprintf(stderr, "replay: manifest suite_sha %s != registry suite_sha %s\n", bundle.Manifest.SuiteSHA, regSuiteSHA)
		return ExitIntegrity
	}
	packs, err := reg.Packs(bundle.Manifest.Suite)
	if err != nil {
		fmt.Fprintf(stderr, "replay: %v\n", err)
		return suiteLookupExitCode(err)
	}
	controlMap := make(map[string]wire.ControlFixture)
	packMap := make(map[string]wire.Pack)
	for _, p := range packs {
		packMap[p.Case.ID] = p
		for _, cf := range p.Controls {
			controlMap[cf.ControlID] = cf
		}
	}

	// Output directory handling: default refusal unless --resume with identical plan digest.
	var existingRun *RunRecord
	cleanOutDir, err := fixture.ValidateRootPath(outDir)
	if err != nil {
		fmt.Fprintf(stderr, "replay: %v\n", err)
		return ExitInvalidInput
	}
	journalPath := filepath.Join(cleanOutDir, journalFileName)
	if resume {
		if err := fixture.EnsurePrivateDir(cleanOutDir); err != nil {
			fmt.Fprintf(stderr, "replay: %v\n", err)
			return ExitInvalidInput
		}
		runPath := filepath.Join(cleanOutDir, runFileName)
		runInfo, statErr := os.Lstat(runPath)
		if statErr == nil {
			if !runInfo.Mode().IsRegular() {
				fmt.Fprintf(stderr, "replay: existing %s is not a regular file\n", runFileName)
				return ExitIntegrity
			}
			prev, err := loadRunRecord(cleanOutDir)
			if err != nil {
				fmt.Fprintf(stderr, "replay: load existing run.json for resume: %v\n", err)
				return ExitIntegrity
			}
			if prev.Kind != kindRunRecord {
				fmt.Fprintf(stderr, "replay: resume invalid run.json kind %q\n", prev.Kind)
				return ExitIntegrity
			}
			if prev.PlanSHA != bundle.Plan.PlanSHA {
				fmt.Fprintf(stderr, "replay: resume plan_sha mismatch: existing=%s want=%s\n", prev.PlanSHA, bundle.Plan.PlanSHA)
				return ExitIntegrity
			}
			if prev.ProtocolSHA != bundle.Manifest.ProtocolSHA {
				fmt.Fprintf(stderr, "replay: resume protocol_sha mismatch: existing=%s want=%s\n", prev.ProtocolSHA, bundle.Manifest.ProtocolSHA)
				return ExitIntegrity
			}
			if err := prev.Protocol.Validate(); err != nil {
				fmt.Fprintf(stderr, "replay: resume invalid protocol in run.json: %v\n", err)
				return ExitIntegrity
			}
			prevProtoSHA, err := wire.CanonicalSHA256(prev.Protocol)
			if err != nil || prevProtoSHA != prev.ProtocolSHA {
				fmt.Fprintf(stderr, "replay: resume protocol digest mismatch in run.json\n")
				return ExitIntegrity
			}
			if prev.Suite != bundle.Manifest.Suite || prev.SuiteSHA != bundle.Manifest.SuiteSHA {
				fmt.Fprintf(stderr, "replay: resume suite mismatch: existing=(%s,%s) want=(%s,%s)\n",
					prev.Suite, prev.SuiteSHA, bundle.Manifest.Suite, bundle.Manifest.SuiteSHA)
				return ExitIntegrity
			}
			if prev.Mode != bundle.Plan.Mode || prev.Controls != controls {
				fmt.Fprintf(stderr, "replay: resume mode/controls mismatch: existing=(%s,%s) want=(%s,%s)\n",
					prev.Mode, prev.Controls, bundle.Plan.Mode, controls)
				return ExitIntegrity
			}
			if prev.ProviderCalls != 0 {
				fmt.Fprintf(stderr, "replay: resume run.json recorded non-zero provider_calls=%d\n", prev.ProviderCalls)
				return ExitIntegrity
			}
			if err := validateReplayWorkers(prev.WorkerCount); err != nil {
				fmt.Fprintf(stderr, "replay: resume invalid run %v\n", err)
				return ExitIntegrity
			}
			existingRun = &prev
		} else if !os.IsNotExist(statErr) {
			fmt.Fprintf(stderr, "replay: lstat existing run.json: %v\n", statErr)
			return ExitIntegrity
		}

		// Require an existing, regular, non-empty ledger before calling ledger.Open for any
		// recorded run so ledger.Open never creates an empty journal and replays recorded attempts.
		jInfo, jErr := os.Lstat(journalPath)
		if existingRun != nil {
			if jErr != nil {
				fmt.Fprintf(stderr, "replay: existing run.json requires existing ledger %s: %v\n", journalFileName, jErr)
				return ExitIntegrity
			}
			if !jInfo.Mode().IsRegular() {
				fmt.Fprintf(stderr, "replay: ledger %s is not a regular file\n", journalFileName)
				return ExitIntegrity
			}
			if jInfo.Size() == 0 {
				fmt.Fprintf(stderr, "replay: existing run.json cannot resume against zero-length ledger %s (recorded_slots=%d)\n",
					journalFileName, len(existingRun.Slots))
				return ExitIntegrity
			}
		} else if jErr == nil && !jInfo.Mode().IsRegular() {
			fmt.Fprintf(stderr, "replay: ledger %s is not a regular file\n", journalFileName)
			return ExitIntegrity
		} else if jErr != nil && !os.IsNotExist(jErr) {
			fmt.Fprintf(stderr, "replay: lstat ledger %s: %v\n", journalFileName, jErr)
			return ExitIntegrity
		}
	} else {
		if err := ensureFreshOutputDir(cleanOutDir); err != nil {
			fmt.Fprintf(stderr, "replay: %v\n", err)
			return ExitInvalidInput
		}
	}

	// Open single-writer hash-chained journal (fails closed on broken chain or truncated tail).
	j, err := ledger.Open(journalPath)
	if err != nil {
		fmt.Fprintf(stderr, "replay: open ledger: %v\n", err)
		return ExitIntegrity
	}
	journalClosed := false
	defer func() {
		if !journalClosed {
			_ = j.Close()
		}
	}()

	// Replay and reconcile existing ledger state BEFORE queuing any slots for execution.
	// Never resubmit an unsettled post-send slot (D03/D09 invariant).
	replayedEvents, err := j.Replay()
	if err != nil {
		fmt.Fprintf(stderr, "replay: replay ledger: %v\n", err)
		return ExitIntegrity
	}
	reconciled, err := ledger.Reconcile(replayedEvents)
	if err != nil {
		fmt.Fprintf(stderr, "replay: reconcile ledger: %v\n", err)
		return ExitIntegrity
	}
	if len(reconciled.UnsettledSlots) > 0 {
		first := reconciled.UnsettledSlots[0]
		fmt.Fprintf(stderr, "replay: unsettled post-send slot(s) detected (identity_unknown, never-resubmit): count=%d slot=%s attempt=%d send_seq=%d identity_status=%s\n",
			len(reconciled.UnsettledSlots), first.SlotID, first.AttemptNo, first.SendSeq, first.IdentityStatus)
		return ExitIntegrity
	}
	for _, st := range reconciled.Slots {
		if _, inPlan := bundle.Plan.SlotByID(st.SlotID); !inPlan {
			fmt.Fprintf(stderr, "replay: ledger contains slot %s not present in plan %s\n", st.SlotID, bundle.Plan.PlanSHA)
			return ExitIntegrity
		}
		if st.Unsettled || (st.Dispatched && !st.Observed) {
			fmt.Fprintf(stderr, "replay: unsettled post-send slot %s (attempt=%d seq=%d identity_status=%s; never-resubmit)\n",
				st.SlotID, st.LastAttemptNo, st.LastSeq, st.IdentityStatus)
			return ExitIntegrity
		}
		if st.Dispatched && !st.Sealed {
			fmt.Fprintf(stderr, "replay: dispatched slot %s is unsealed (last_event=%s); cannot resubmit\n",
				st.SlotID, st.LastEventKind)
			return ExitIntegrity
		}
		if !st.Sealed && st.LastEventKind != "" {
			fmt.Fprintf(stderr, "replay: slot %s has incomplete unsealed ledger state (last_event=%s); cannot re-freeze\n",
				st.SlotID, st.LastEventKind)
			return ExitIntegrity
		}
	}

	// Enforce strict bidirectional bijection (record <-> sealed ledger state) BEFORE queuing.
	completedSlots := make(map[string]bool)
	existingSlotRecords := make(map[string]RunSlotRecord)
	if existingRun != nil {
		if err := verifySealedRunBijection(*existingRun, replayedEvents, reconciled, &bundle); err != nil {
			fmt.Fprintf(stderr, "replay: resume consistency check failed: %v\n", err)
			return ExitIntegrity
		}
		for _, rec := range existingRun.Slots {
			existingSlotRecords[rec.Slot.SlotID] = rec
			completedSlots[rec.Slot.SlotID] = true
		}
	} else if len(reconciled.Slots) > 0 {
		first := reconciled.Slots[0]
		fmt.Fprintf(stderr, "replay: slot %s is sealed in ledger but missing from run.json; cannot resume without recorded output\n", first.SlotID)
		return ExitIntegrity
	}

	// Build remaining slots to execute via FakeTransport (0 provider calls).
	remainingOrder := make([]string, 0, len(bundle.Plan.ExecutionOrder))
	for _, slotID := range bundle.Plan.ExecutionOrder {
		if !completedSlots[slotID] {
			remainingOrder = append(remainingOrder, slotID)
		}
	}

	// Index all distinct packet-committed Limit SHAs per Limit.ID so we verify
	// limits.json was not tampered while still binding each slot to its exact
	// hash-committed pkt.Limit (required when an accepted upstream shard reuses
	// a neutral Limit.ID across distinct Limit specs, e.g. lim_ux_design_s1).
	limitSHAsByID := make(map[string]map[string]bool)
	for _, pkt := range bundle.Packets {
		if err := pkt.Limit.Validate(); err != nil {
			fmt.Fprintf(stderr, "replay: invalid packet limit %q: %v\n", pkt.Limit.ID, err)
			return ExitIntegrity
		}
		lsha, err := wire.CanonicalSHA256(pkt.Limit)
		if err != nil {
			fmt.Fprintf(stderr, "replay: hash packet limit %q: %v\n", pkt.Limit.ID, err)
			return ExitIntegrity
		}
		if limitSHAsByID[pkt.Limit.ID] == nil {
			limitSHAsByID[pkt.Limit.ID] = make(map[string]bool)
		}
		limitSHAsByID[pkt.Limit.ID][lsha] = true
	}
	limitIDs := make([]string, 0, len(bundle.Limits))
	for id := range bundle.Limits {
		limitIDs = append(limitIDs, id)
	}
	slices.Sort(limitIDs)
	for _, id := range limitIDs {
		lim := bundle.Limits[id]
		lsha, err := wire.CanonicalSHA256(lim)
		if err != nil || !limitSHAsByID[id][lsha] {
			fmt.Fprintf(stderr, "replay: limits.json entry %q does not match any frozen packet limit in plan\n", id)
			return ExitIntegrity
		}
	}

	// Prepare slot-indexed FixtureResponses and exact summed budget caps so concurrent
	// workers never race on shared PacketSHA FIFO queues.
	slotByID := make(map[string]wire.Slot, len(bundle.Plan.Slots))
	for _, s := range bundle.Plan.Slots {
		slotByID[s.SlotID] = s
	}
	fixtureBySlot := make(map[string]runner.FixtureResponse, len(remainingOrder))
	bucketCaps := map[string]int64{"fixture_tokens": 10000}
	addCap := func(bucket string, delta int64) error {
		if delta < 0 {
			return fmt.Errorf("negative reservation %d for bucket %q", delta, bucket)
		}
		cur := bucketCaps[bucket]
		if delta > math.MaxInt64-cur {
			return fmt.Errorf("budget cap overflow for bucket %q", bucket)
		}
		bucketCaps[bucket] = cur + delta
		return nil
	}
	for _, slotID := range remainingOrder {
		slot, ok := slotByID[slotID]
		if !ok {
			fmt.Fprintf(stderr, "replay: unknown slot %s\n", slotID)
			return ExitIntegrity
		}
		pkt, ok := bundle.Packets[slot.PacketSHA]
		if !ok {
			fmt.Fprintf(stderr, "replay: missing packet %s for slot %s\n", slot.PacketSHA, slotID)
			return ExitIntegrity
		}
		if _, ok := bundle.Limits[slot.LimitID]; !ok {
			fmt.Fprintf(stderr, "replay: missing limit %q for slot %s\n", slot.LimitID, slotID)
			return ExitIntegrity
		}
		if pkt.Limit.ID != slot.LimitID {
			fmt.Fprintf(stderr, "replay: packet limit_id %q != slot limit_id %q for slot %s\n", pkt.Limit.ID, slot.LimitID, slotID)
			return ExitIntegrity
		}
		for bucket, amt := range pkt.Limit.BucketReservations {
			if err := addCap(bucket, amt); err != nil {
				fmt.Fprintf(stderr, "replay: %v\n", err)
				return ExitIntegrity
			}
		}
		ctrlID, ok := bundle.Manifest.ArmControls[slotID]
		if !ok {
			fmt.Fprintf(stderr, "replay: missing control mapping for slot %s\n", slotID)
			return ExitIntegrity
		}
		cf, ok := controlMap[ctrlID]
		if !ok {
			fmt.Fprintf(stderr, "replay: control %q not found in registry\n", ctrlID)
			return ExitIntegrity
		}
		rawSub, err := wire.CanonicalMarshal(cf.Submission)
		if err != nil {
			fmt.Fprintf(stderr, "replay: marshal control submission %s: %v\n", ctrlID, err)
			return ExitIntegrity
		}
		inTok := int64(256)
		outTok := int64(64)
		fixtureBySlot[slotID] = runner.FixtureResponse{
			RawSubmission:      rawSub,
			Proofs:             cf.Proofs,
			Termination:        wire.TermCompleted,
			RequestedRef:       "neutral_fixture_ref",
			ResolvedRef:        "neutral_fixture_ref",
			ObservedModelChain: []string{"neutral_fixture_ref"},
			Cost: wire.CostRecord{
				InputTokens:  &inTok,
				OutputTokens: &outTok,
				ToolCalls:    0,
				WallMS:       10,
				QueueMS:      0,
				NativeUnits:  map[string]int64{"fixture_tokens": 320},
			},
		}
	}

	acct, err := ledger.NewAccountant(ledger.BudgetPool{BucketCaps: bucketCaps})
	if err != nil {
		fmt.Fprintf(stderr, "replay: init budget accountant: %v\n", err)
		return ExitMissingCapability
	}

	admitter := policy.NewDefault()
	routeFactsFn := func(slot wire.Slot) wire.RouteFacts {
		p := packMap[slot.CaseID]
		return wire.RouteFacts{
			Kind:                 wire.KindRouteFacts,
			Domains:              []string{p.Case.Domain},
			TouchesML:            p.Case.TouchesML,
			Classified:           true,
			Operation:            p.Case.Operation,
			Responsibility:       p.Case.Responsibility,
			Risk:                 p.Case.Risk,
			ReadOnly:             p.Case.ReadOnly,
			FamilyClass:          policy.ClassAlpha,
			ModelClass:           policy.ClassAlpha,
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
			Phase:                "preflight",
			PolicySHA:            policy.PolicySourceSHA256(),
		}
	}

	var totalProviderCalls atomic.Int64
	newResultsBySlot := make(map[string]runner.SlotResult, len(remainingOrder))
	if len(remainingOrder) > 0 {
		// Execute each slot through runner.Replay inside a bounded worker pool using a
		// per-slot FakeTransport (bound strictly to slot.PacketSHA -> that slot's fixture)
		// so --workers 1 and --workers 4 never swap responses across shared PacketSHAs.
		// Results are sorted by canonical SlotID before appending to the single-writer
		// journal so journal.jsonl is byte-identical across worker counts.
		execOne := func(slotID string) (runner.SlotResult, error) {
			slot := slotByID[slotID]
			pkt, ok := bundle.Packets[slot.PacketSHA]
			if !ok {
				return runner.SlotResult{}, fmt.Errorf("missing packet %s for slot %s", slot.PacketSHA, slotID)
			}
			lim := pkt.Limit
			singlePlan, err := buildSingleSlotPlan(bundle.Plan, slot)
			if err != nil {
				return runner.SlotResult{}, err
			}
			var activeRunner wire.Runner
			if runnerOverride != nil {
				activeRunner = runnerOverride
			} else {
				ft := runner.NewFakeTransport()
				ft.SetClock(func() int64 { return smokeFreezeTimeNS })
				ft.RegisterByPacketSHA(slot.PacketSHA, fixtureBySlot[slotID])
				activeRunner = ft
			}
			res, err := runner.Replay(context.Background(), runner.ReplayConfig{
				Plan:         singlePlan,
				Packets:      map[string]wire.Packet{slot.PacketSHA: pkt},
				Limits:       map[string]wire.Limit{slot.LimitID: lim},
				Runner:       activeRunner,
				Admitter:     admitter,
				RouteFactsFn: routeFactsFn,
				Budget:       acct,
				Workers:      1,
				Effort:       "standard",
				NowNS:        func() int64 { return smokeFreezeTimeNS },
			})
			if pc, ok := activeRunner.(interface{ ProviderCalls() int64 }); ok {
				totalProviderCalls.Add(pc.ProviderCalls())
			}
			if err != nil {
				return runner.SlotResult{}, fmt.Errorf("slot %s: %w", slotID, err)
			}
			if len(res.Results) != 1 {
				return runner.SlotResult{}, fmt.Errorf("slot %s: expected 1 result, got %d", slotID, len(res.Results))
			}
			return res.Results[0], nil
		}

		type slotOutcome struct {
			slotID string
			res    runner.SlotResult
			err    error
		}
		outcomes := make([]slotOutcome, len(remainingOrder))
		if workers == 1 {
			for i, sid := range remainingOrder {
				sr, err := execOne(sid)
				outcomes[i] = slotOutcome{slotID: sid, res: sr, err: err}
				if err != nil {
					break
				}
			}
		} else {
			jobs := make(chan int, len(remainingOrder))
			for i := range remainingOrder {
				jobs <- i
			}
			close(jobs)
			var wg sync.WaitGroup
			for range workers {
				wg.Add(1)
				go func() {
					defer wg.Done()
					for idx := range jobs {
						sid := remainingOrder[idx]
						sr, err := execOne(sid)
						outcomes[idx] = slotOutcome{slotID: sid, res: sr, err: err}
					}
				}()
			}
			wg.Wait()
		}

		slices.SortFunc(outcomes, func(a, b slotOutcome) int {
			return cmp.Compare(a.slotID, b.slotID)
		})
		for _, oc := range outcomes {
			if oc.slotID == "" {
				continue
			}
			if oc.err != nil {
				fmt.Fprintf(stderr, "replay: runner execution failed: %v\n", oc.err)
				return ExitIntegrity
			}
		}
		for _, oc := range outcomes {
			sr := oc.res
			if sr.Attempt.Termination == wire.TermPolicyBlock || sr.Attempt.Termination == wire.TermBudgetBlock {
				fmt.Fprintf(stderr, "replay: slot %s blocked before dispatch (termination=%s)\n", sr.Slot.SlotID, sr.Attempt.Termination)
				return ExitMissingCapability
			}
			if sr.Attempt.Termination != wire.TermCompleted {
				fmt.Fprintf(stderr, "replay: slot %s did not complete cleanly (termination=%s)\n", sr.Slot.SlotID, sr.Attempt.Termination)
				return ExitIntegrity
			}
		}
		for _, oc := range outcomes {
			sr := oc.res
			newResultsBySlot[sr.Slot.SlotID] = sr
			attemptSHA, err := wire.CanonicalSHA256(sr.Attempt)
			if err != nil {
				fmt.Fprintf(stderr, "replay: hash attempt %s: %v\n", sr.Slot.SlotID, err)
				return ExitIntegrity
			}
			for _, kind := range []string{
				wire.EventFreeze,
				wire.EventReserve,
				wire.EventResolve,
				wire.EventPreflight,
				wire.EventSend,
				wire.EventObserve,
				wire.EventSeal,
			} {
				if _, err := j.AppendNew(sr.Slot.SlotID, sr.Attempt.AttemptNo, kind, attemptSHA); err != nil {
					fmt.Fprintf(stderr, "replay: append ledger %s (%s): %v\n", sr.Slot.SlotID, kind, err)
					return ExitIntegrity
				}
			}
		}
	}

	providerCalls := totalProviderCalls.Load()
	if providerCalls != 0 {
		fmt.Fprintf(stderr, "replay: unexpected non-zero provider_calls=%d\n", providerCalls)
		return ExitIntegrity
	}

	// If resuming a fully completed run, leave verified run.json, run_slots.jsonl, and journal.jsonl untouched.
	if existingRun != nil && len(remainingOrder) == 0 {
		journalClosed = true
		if err := j.Close(); err != nil {
			fmt.Fprintf(stderr, "replay: close ledger: %v\n", err)
			return ExitIntegrity
		}
		fmt.Fprintf(stdout, "replay: ok slots=%d executed=0 resumed=%d provider_calls=%d summary_sha=%s ledger_head=%s workers=%d\n",
			len(existingRun.Slots), len(completedSlots), providerCalls, existingRun.SummarySHA, existingRun.LedgerHead, workers)
		return ExitOK
	}

	// Merge existing + new slot records in canonical SlotID order.
	allSlotRecords := make([]RunSlotRecord, 0, len(bundle.Plan.Slots))
	for _, s := range bundle.Plan.Slots {
		var rec RunSlotRecord
		if sr, ok := newResultsBySlot[s.SlotID]; ok {
			dec := wire.AdmissionDecision{Verdict: wire.VerdictAllow, Reason: wire.ReasonAllowed}
			if sr.Decision != nil {
				dec = *sr.Decision
			}
			rec = RunSlotRecord{
				Slot:          sr.Slot,
				CaseID:        bundle.Manifest.SlotCases[s.SlotID],
				ControlID:     bundle.Manifest.ArmControls[s.SlotID],
				Admission:     dec,
				Attempt:       sr.Attempt,
				RawSubmission: sr.Execution.RawSubmission,
				Proofs:        sr.Execution.Proofs,
			}
		} else if prev, ok := existingSlotRecords[s.SlotID]; ok {
			rec = prev
		} else {
			fmt.Fprintf(stderr, "replay: missing slot result for %s\n", s.SlotID)
			return ExitIntegrity
		}
		allSlotRecords = append(allSlotRecords, rec)
	}

	summarySHA, err := computeRunSummarySHA(bundle.Plan.PlanSHA, bundle.Plan.Mode, allSlotRecords)
	if err != nil {
		fmt.Fprintf(stderr, "replay: hash summary: %v\n", err)
		return ExitIntegrity
	}

	_, headSHA := j.Head()
	runRec := RunRecord{
		Kind:          kindRunRecord,
		Suite:         bundle.Manifest.Suite,
		SuiteSHA:      bundle.Manifest.SuiteSHA,
		Mode:          bundle.Plan.Mode,
		Controls:      controls,
		Protocol:      bundle.Protocol,
		ProtocolSHA:   bundle.Manifest.ProtocolSHA,
		PlanSHA:       bundle.Plan.PlanSHA,
		LedgerHead:    headSHA,
		SummarySHA:    summarySHA,
		WorkerCount:   int64(workers),
		ProviderCalls: providerCalls,
		Slots:         allSlotRecords,
	}
	if err := saveRunRecord(cleanOutDir, runRec, bundle.Manifest.Suite == SuiteQ0); err != nil {
		fmt.Fprintf(stderr, "replay: write run record: %v\n", err)
		return ExitIntegrity
	}
	journalClosed = true
	if err := j.Close(); err != nil {
		fmt.Fprintf(stderr, "replay: close ledger: %v\n", err)
		return ExitIntegrity
	}

	fmt.Fprintf(stdout, "replay: ok slots=%d executed=%d resumed=%d provider_calls=%d summary_sha=%s ledger_head=%s workers=%d\n",
		len(allSlotRecords), len(newResultsBySlot), len(completedSlots), providerCalls, summarySHA, headSHA, workers)
	return ExitOK
}

func buildSingleSlotPlan(base runner.Plan, slot wire.Slot) (runner.Plan, error) {
	slots := []wire.Slot{slot}
	order := []string{slot.SlotID}
	sha, err := wire.CanonicalSHA256(struct {
		Kind           string      `json:"kind"`
		Mode           string      `json:"mode"`
		ProtocolSHA    string      `json:"protocol_sha"`
		Seed           uint64      `json:"seed"`
		Slots          []wire.Slot `json:"slots"`
		ExecutionOrder []string    `json:"execution_order"`
	}{
		Kind:           base.Kind,
		Mode:           base.Mode,
		ProtocolSHA:    base.ProtocolSHA,
		Seed:           base.Seed,
		Slots:          slots,
		ExecutionOrder: order,
	})
	if err != nil {
		return runner.Plan{}, fmt.Errorf("hash single-slot plan %s: %w", slot.SlotID, err)
	}
	return runner.Plan{
		Kind:           base.Kind,
		Mode:           base.Mode,
		ProtocolSHA:    base.ProtocolSHA,
		Seed:           base.Seed,
		Slots:          slots,
		ExecutionOrder: order,
		PlanSHA:        sha,
	}, nil
}

type builtReport struct {
	report       report.Report
	reportJSON   []byte
	reportMD     string
	analysis     analysis.Report
	analysisJSON []byte
	analysisMD   string
	gradesFile   string
	gradesBytes  []byte
}

// buildReportFromRun independently validates the ledger, grades every slot from immutable
// inputs, builds both report.Report (D08) and analysis.Report (D15), and enforces that
// fixture runs hold all awards and account for every exclusion.
func buildReportFromRun(reg *Registry, runDir string) (builtReport, error) {
	runRec, err := loadRunRecord(runDir)
	if err != nil {
		return builtReport{}, fmt.Errorf("load run.json: %w", err)
	}
	if err := runRec.Protocol.Validate(); err != nil {
		return builtReport{}, fmt.Errorf("validate run protocol: %w", err)
	}
	protoSHA, err := wire.CanonicalSHA256(runRec.Protocol)
	if err != nil || protoSHA != runRec.ProtocolSHA {
		return builtReport{}, fmt.Errorf("run protocol_sha mismatch")
	}
	suiteSHA, err := reg.SuiteDigest(runRec.Suite)
	if err != nil {
		return builtReport{}, err
	}
	if suiteSHA != runRec.SuiteSHA {
		return builtReport{}, fmt.Errorf("run suite_sha %s != registry suite_sha %s", runRec.SuiteSHA, suiteSHA)
	}

	// Read and verify the existing ledger read-only (never create or mutate files in runDir).
	events, reconciled, err := readJournalReadOnly(filepath.Join(runDir, journalFileName))
	if err != nil {
		return builtReport{}, err
	}
	if err := verifySealedRunBijection(runRec, events, reconciled, nil); err != nil {
		return builtReport{}, fmt.Errorf("run/ledger consistency check failed: %w", err)
	}

	toolsSHA, err := wire.CanonicalSHA256(runRec.Protocol.Tools)
	if err != nil {
		return builtReport{}, fmt.Errorf("hash protocol tools: %w", err)
	}

	slotRecords := make([]report.SlotRecord, 0, len(runRec.Slots))
	slotMeta := make(map[string]analysis.SlotExtension, len(runRec.Slots))
	grades := make([]wire.Grade, 0, len(runRec.Slots))

	sortedSlots := slices.Clone(runRec.Slots)
	slices.SortFunc(sortedSlots, func(a, b RunSlotRecord) int {
		return cmp.Compare(a.Slot.SlotID, b.Slot.SlotID)
	})

	for _, rs := range sortedSlots {
		pack, err := reg.PackByCaseID(runRec.Suite, rs.CaseID)
		if err != nil {
			return builtReport{}, err
		}
		grader, err := reg.GraderFor(runRec.Suite, rs.CaseID)
		if err != nil {
			return builtReport{}, err
		}

		isSibling := false
		for _, cf := range pack.Controls {
			if cf.ControlID == rs.ControlID {
				isSibling = cf.ControlKind == wire.ControlSibling
				break
			}
		}
		slotMeta[rs.Slot.SlotID] = analysis.SlotExtension{
			ToolsSHA:         toolsSHA,
			IsSiblingControl: isSibling,
		}

		// Resolve exact packet (base or sibling) matching slot.PacketSHA.
		pkt := pack.Packet
		if rs.Slot.PacketSHA != pack.Case.PacketSHA {
			found := false
			for _, cf := range pack.Controls {
				if cf.SiblingPacket != nil && cf.PacketSHA == rs.Slot.PacketSHA {
					pkt = *cf.SiblingPacket
					found = true
					break
				}
			}
			if !found {
				return builtReport{}, fmt.Errorf("packet_sha %s not found in pack %s", rs.Slot.PacketSHA, rs.CaseID)
			}
		}

		attemptCopy := rs.Attempt
		var gradePtr *wire.Grade
		var confPtr *int64
		if rs.Attempt.Termination == wire.TermCompleted {
			var sub wire.Submission
			if err := wire.DecodeStrictValue(rs.RawSubmission, &sub); err != nil {
				return builtReport{}, fmt.Errorf("decode submission for slot %s: %w", rs.Slot.SlotID, err)
			}
			g, err := grader.Grade(wire.GradeInput{
				Packet:     pkt,
				Oracle:     pack.Oracle,
				Submission: sub,
				Proofs:     rs.Proofs,
			})
			if err != nil {
				return builtReport{}, fmt.Errorf("grade slot %s: %w", rs.Slot.SlotID, err)
			}
			grades = append(grades, g)
			gradeCopy := g
			conf := sub.ConfidenceBP
			gradePtr = &gradeCopy
			confPtr = &conf
		}

		slotRecords = append(slotRecords, report.SlotRecord{
			Slot:           rs.Slot,
			Origin:         rs.Attempt.Origin,
			Domain:         pack.Case.Domain,
			Operation:      pack.Case.Operation,
			Responsibility: pack.Case.Responsibility,
			Risk:           pack.Case.Risk,
			Tier:           pack.Case.Tier,
			Admission:      rs.Admission,
			Attempt:        &attemptCopy,
			Grade:          gradePtr,
			ConfidenceBP:   confPtr,
		})
	}

	toolPins, err := reg.ToolPinsFor(runRec.Suite)
	if err != nil {
		return builtReport{}, err
	}
	pins := report.DefaultPins(runRec.Protocol.GraderVersion, runRec.Protocol, toolPins)
	// Normalize Reproducibility.WorkerCount to 1 (matching the canonical single-writer
	// ledger stream and preserving D10 smoke parity) so fresh --workers 1 and --workers 4
	// runs produce byte-identical report.json, report.md, analysis.json, and analysis.md;
	// the actual replay worker count is preserved in run.json (RunRecord.WorkerCount).
	repIn := report.Input{
		Protocol: runRec.Protocol,
		SuiteSHA: runRec.SuiteSHA,
		Pins:     pins,
		Reproducibility: report.ReproducibilityInfo{
			Status:       report.ReproSynthetic,
			LedgerHead:   runRec.LedgerHead,
			WorkerCount:  1,
			ReplayMatch:  true,
			OriginPolicy: "fixture_only",
		},
		GradesLocked: true,
		Slots:        slotRecords,
	}
	rep, err := report.Build(repIn)
	if err != nil {
		return builtReport{}, fmt.Errorf("build report: %w", err)
	}
	repJSON, err := report.MarshalCanonicalJSON(rep)
	if err != nil {
		return builtReport{}, fmt.Errorf("marshal report: %w", err)
	}
	repMD, err := report.RenderMarkdown(rep)
	if err != nil {
		return builtReport{}, fmt.Errorf("render markdown: %w", err)
	}

	anRep, err := analysis.Build(analysis.Input{
		ReportInput:           repIn,
		ExpectedBaseReportSHA: rep.ReportSHA,
		SlotMeta:              slotMeta,
		Contrasts:             []pairs.Contrast{},
		Config: analysis.Config{
			Stats: stats.ContrastConfig{
				Bootstrap: stats.BootstrapConfig{
					Seed:        runRec.Protocol.RandomizationSeed,
					ProtocolSHA: runRec.ProtocolSHA,
				},
			},
		},
	})
	if err != nil {
		return builtReport{}, fmt.Errorf("build analysis: %w", err)
	}
	anJSON, err := analysis.MarshalCanonicalJSON(anRep)
	if err != nil {
		return builtReport{}, fmt.Errorf("marshal analysis: %w", err)
	}
	anMD, err := analysis.RenderMarkdown(anRep)
	if err != nil {
		return builtReport{}, fmt.Errorf("render analysis markdown: %w", err)
	}

	// Fail closed if any fixture run ever attempts to emit an award.
	if runRec.Mode == wire.OriginFixture {
		if rep.Recommendation != wire.HoldSynthetic || anRep.Recommendation != wire.HoldSynthetic {
			return builtReport{}, fmt.Errorf("fixture run emitted non-hold recommendation (report=%q analysis=%q)", rep.Recommendation, anRep.Recommendation)
		}
		for _, dd := range rep.DomainDecisions {
			if dd.Recommendation == wire.RecommendCandidateForReview {
				return builtReport{}, fmt.Errorf("fixture run awarded domain %q in report", dd.Domain)
			}
		}
		for _, dd := range anRep.DomainDecisions {
			if dd.Recommendation == wire.RecommendCandidateForReview {
				return builtReport{}, fmt.Errorf("fixture run awarded domain %q in analysis", dd.Domain)
			}
		}
	}

	gradesFile, gradesBytes, err := serializeGrades(grades, runRec.Suite == SuiteQ0)
	if err != nil {
		return builtReport{}, err
	}

	return builtReport{
		report:       rep,
		reportJSON:   repJSON,
		reportMD:     repMD,
		analysis:     anRep,
		analysisJSON: anJSON,
		analysisMD:   anMD,
		gradesFile:   gradesFile,
		gradesBytes:  gradesBytes,
	}, nil
}

// runReport implements `decathlon report --run <dir> --out <dir>`.
func runReport(reg *Registry, args []string, stdout, stderr io.Writer) int {
	var (
		runDir string
		outDir string
	)
	if err := parseFlagsStrict("report", args, func(fs *flag.FlagSet) {
		fs.StringVar(&runDir, "run", "", "immutable run directory produced by replay")
		fs.StringVar(&outDir, "out", "", "fresh private output directory for report")
	}, stderr); err != nil {
		fmt.Fprintf(stderr, "report: %v\n", err)
		return ExitInvalidInput
	}
	if runDir == "" || outDir == "" {
		fmt.Fprintln(stderr, "report: --run and --out are required")
		return ExitInvalidInput
	}
	// Do not create or change a destination until the sealed input validates.
	built, err := buildReportFromRun(reg, runDir)
	if err != nil {
		fmt.Fprintf(stderr, "report: %v\n", err)
		return ExitIntegrity
	}
	if err := ensureFreshOutputDir(outDir); err != nil {
		fmt.Fprintf(stderr, "report: %v\n", err)
		return ExitInvalidInput
	}

	if err := writeFileAtomic(filepath.Join(outDir, reportJSONFileName), built.reportJSON); err != nil {
		fmt.Fprintf(stderr, "report: write report.json: %v\n", err)
		return ExitIntegrity
	}
	if err := writeFileAtomic(filepath.Join(outDir, reportMDFileName), []byte(built.reportMD)); err != nil {
		fmt.Fprintf(stderr, "report: write report.md: %v\n", err)
		return ExitIntegrity
	}
	if err := writeFileAtomic(filepath.Join(outDir, analysisJSONFileName), built.analysisJSON); err != nil {
		fmt.Fprintf(stderr, "report: write analysis.json: %v\n", err)
		return ExitIntegrity
	}
	if err := writeFileAtomic(filepath.Join(outDir, analysisMDFileName), []byte(built.analysisMD)); err != nil {
		fmt.Fprintf(stderr, "report: write analysis.md: %v\n", err)
		return ExitIntegrity
	}
	if err := writeFileAtomic(filepath.Join(outDir, built.gradesFile), built.gradesBytes); err != nil {
		fmt.Fprintf(stderr, "report: write %s: %v\n", built.gradesFile, err)
		return ExitIntegrity
	}

	fmt.Fprintf(stdout, "report: ok recommendation=%s planned=%d scored=%d passed=%d failed=%d excluded=%d report_sha=%s analysis_sha=%s\n",
		built.report.Recommendation,
		built.report.OverallCounts.Planned,
		built.report.OverallCounts.Scored,
		built.report.OverallCounts.Passed,
		built.report.OverallCounts.Failed,
		built.analysis.Coverage.Overall.Excluded,
		built.report.ReportSHA,
		built.analysis.AnalysisSHA)
	return ExitOK
}

// runVerify implements `decathlon verify --run <dir> --report <dir>`.
// It independently reconstructs report, analysis, and grades from --run rather
// than trusting saved totals.
func runVerify(reg *Registry, args []string, stdout, stderr io.Writer) int {
	var (
		runDir    string
		reportDir string
	)
	if err := parseFlagsStrict("verify", args, func(fs *flag.FlagSet) {
		fs.StringVar(&runDir, "run", "", "immutable run directory produced by replay")
		fs.StringVar(&reportDir, "report", "", "report directory to independently verify")
	}, stderr); err != nil {
		fmt.Fprintf(stderr, "verify: %v\n", err)
		return ExitInvalidInput
	}
	if runDir == "" || reportDir == "" {
		fmt.Fprintln(stderr, "verify: --run and --report are required")
		return ExitInvalidInput
	}

	if err := validateInputDir(reportDir); err != nil {
		fmt.Fprintf(stderr, "verify: %v\n", err)
		return ExitIntegrity
	}
	savedJSON, savedRep, err := readReportJSON(filepath.Join(reportDir, reportJSONFileName))
	if err != nil {
		fmt.Fprintf(stderr, "verify: load report.json: %v\n", err)
		return ExitIntegrity
	}
	if err := report.VerifyReportDigest(savedRep); err != nil {
		fmt.Fprintf(stderr, "verify: saved report digest check failed: %v\n", err)
		return ExitIntegrity
	}
	savedMD, err := readRegularFile(filepath.Join(reportDir, reportMDFileName), wire.MaxPackBytes)
	if err != nil {
		fmt.Fprintf(stderr, "verify: load report.md: %v\n", err)
		return ExitIntegrity
	}

	// Independently recompute from immutable run inputs.
	rebuilt, err := buildReportFromRun(reg, runDir)
	if err != nil {
		fmt.Fprintf(stderr, "verify: independent recomputation failed: %v\n", err)
		return ExitIntegrity
	}
	if savedRep.ReportSHA != rebuilt.report.ReportSHA {
		fmt.Fprintf(stderr, "verify: report_sha mismatch: saved=%s recomputed=%s\n", savedRep.ReportSHA, rebuilt.report.ReportSHA)
		return ExitIntegrity
	}
	if !bytes.Equal(savedJSON, rebuilt.reportJSON) {
		fmt.Fprintln(stderr, "verify: report.json canonical bytes differ from independent recomputation")
		return ExitIntegrity
	}
	if !bytes.Equal(savedMD, []byte(rebuilt.reportMD)) {
		fmt.Fprintln(stderr, "verify: report.md bytes differ from independent recomputation")
		return ExitIntegrity
	}

	savedAnJSON, savedAn, err := readAnalysisJSON(filepath.Join(reportDir, analysisJSONFileName))
	if err != nil {
		fmt.Fprintf(stderr, "verify: load analysis.json: %v\n", err)
		return ExitIntegrity
	}
	if err := analysis.Verify(savedAn); err != nil {
		fmt.Fprintf(stderr, "verify: saved analysis digest check failed: %v\n", err)
		return ExitIntegrity
	}
	if savedAn.AnalysisSHA != rebuilt.analysis.AnalysisSHA || !bytes.Equal(savedAnJSON, rebuilt.analysisJSON) {
		fmt.Fprintln(stderr, "verify: analysis.json differs from independent recomputation")
		return ExitIntegrity
	}
	savedAnMD, err := readRegularFile(filepath.Join(reportDir, analysisMDFileName), wire.MaxPackBytes)
	if err != nil {
		fmt.Fprintf(stderr, "verify: load analysis.md: %v\n", err)
		return ExitIntegrity
	}
	if !bytes.Equal(savedAnMD, []byte(rebuilt.analysisMD)) {
		fmt.Fprintln(stderr, "verify: analysis.md bytes differ from independent recomputation")
		return ExitIntegrity
	}

	savedGrades, err := readRegularFile(filepath.Join(reportDir, rebuilt.gradesFile), wire.MaxPackBytes)
	if err != nil {
		fmt.Fprintf(stderr, "verify: load %s: %v\n", rebuilt.gradesFile, err)
		return ExitIntegrity
	}
	if !bytes.Equal(savedGrades, rebuilt.gradesBytes) {
		fmt.Fprintf(stderr, "verify: %s bytes differ from independent recomputation\n", rebuilt.gradesFile)
		return ExitIntegrity
	}

	fmt.Fprintf(stdout, "verify: ok report_sha=%s analysis_sha=%s recommendation=%s\n",
		rebuilt.report.ReportSHA, rebuilt.analysis.AnalysisSHA, rebuilt.report.Recommendation)
	return ExitOK
}
