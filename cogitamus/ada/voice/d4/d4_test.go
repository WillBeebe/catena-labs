package d4

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/WillBeebe/catena-labs/cogitamus/ada/memory/c3"
	"github.com/WillBeebe/catena-labs/cogitamus/ada/replay"
	"github.com/WillBeebe/catena-labs/cogitamus/ada/voice"
	"github.com/WillBeebe/catena-labs/cogitamus/ada/voice/d3"
	"github.com/WillBeebe/catena-labs/cogitamus/ada/voice/d4/internal/d4policy"
)

const (
	pinnedD4CompilerModule  = "github.com/WillBeebe/fari/wire@v0.0.0-20261224061007-f0b860dd2fc2"
	pinnedD4SourceSHA256    = "07242960d06a74e5cf3365fda18507a04f058924e94a7d4a8c9ed100428cfe49"
	pinnedD4IfaceDigest     = "8cd7a7ec21190fe02c2d82ca2353e89d68fd873b46a102adbbcc7db5004b9bc3"
	pinnedD4PlanDigest      = "8fc426667f14a9ae2a7e75f71936eb938a96c0a4170c9541f5a3acdbc395bfbc"
	pinnedD4GenGoSHA256     = "108cba76c48e3a56c15a281d2cd4e14fb15be6781e7ae99c5ee7b45410f9fa53"
	headFari4D4Commit       = "091f2fba48e242e87b378597a6c646967b0fc758"
	headFari4D4SourceSHA    = "cf6069fbb62fc4436387a0a5949fe00bda093db3b6e11c8b6256065ff3969606"
	headFari4D4GenGoSHA256  = "42aafbf718820b51bcf6e4353879c12ae753af1425c457beea277a8ac4e643d1"
	pinnedHeadFari4D4TriSHA = "c4e9a0949df3eadb2919a08a05e8d0a5c12ba195a19ed4a10726653c9d922e90"
	pinnedHeadD4OKTrue      = 107
	pinnedHeadD4OKFalse     = 2995
	pinnedHeadD4RangeErr    = 2802
)

func d4GoCmdEnvNoWork() []string {
	env := make([]string, 0, len(os.Environ())+1)
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GOWORK=") {
			env = append(env, kv)
		}
	}
	return append(env, "GOWORK=off")
}

func verifyD4HeadBlobSHA256(t *testing.T, commit, relPath, wantSHA string) {
	t.Helper()
	if out, err := exec.Command("git", "cat-file", "-e", commit).CombinedOutput(); err != nil {
		t.Fatalf("historical Fari 4 commit %s unavailable in git: %v\n%s", commit, err, out)
	}
	raw, err := exec.Command("git", "show", commit+":"+relPath).Output()
	if err != nil {
		t.Fatalf("git show %s:%s failed: %v", commit, relPath, err)
	}
	sum := sha256.Sum256(raw)
	got := hex.EncodeToString(sum[:])
	if got != wantSHA {
		t.Fatalf("historical Fari 4 blob %s:%s SHA-256 mismatch: got=%s want=%s", commit, relPath, got, wantSHA)
	}
	t.Logf("verified historical Fari 4 blob %s:%s sha256=%s", commit, relPath, got)
}

func TestFariSourcePinAndCorpusAgreement(t *testing.T) {
	src, err := os.ReadFile("policy.fari")
	if err != nil {
		t.Fatalf("read policy.fari: %v", err)
	}
	if !strings.HasPrefix(strings.TrimSpace(string(src)), "fari 5") {
		t.Fatal("d4/policy.fari must start with 'fari 5'")
	}
	sum := sha256.Sum256(src)
	fileSHA := hex.EncodeToString(sum[:])
	if fileSHA != d4policy.FariSourceDigest || fileSHA != PolicySourceSHA256() {
		t.Fatalf("policy.fari SHA-256 mismatch: file=%s generated=%s wrapper=%s (run go generate ./cogitamus/ada/voice/d4/...)",
			fileSHA, d4policy.FariSourceDigest, PolicySourceSHA256())
	}
	if fileSHA != pinnedD4SourceSHA256 {
		t.Fatalf("policy.fari pinned SHA-256 mismatch: file=%s pinned=%s", fileSHA, pinnedD4SourceSHA256)
	}
	if d4policy.FariEdition != "fari 5" || d4policy.FariABI != "fari.application/1" ||
		d4policy.FariTarget != "go_lib" || d4policy.FariCompilerProfile != "ada_voice_d4_policy" ||
		d4policy.FariInterfaceDigest != pinnedD4IfaceDigest || d4policy.FariPlanDigest != pinnedD4PlanDigest {
		t.Fatalf("Fari 5 metadata/digest pin mismatch: edition=%q abi=%q target=%q profile=%q iface=%q plan=%q",
			d4policy.FariEdition, d4policy.FariABI, d4policy.FariTarget, d4policy.FariCompilerProfile,
			d4policy.FariInterfaceDigest, d4policy.FariPlanDigest)
	}

	committedPath := filepath.Join("internal", "d4policy", "policy_gen.go")
	committed, rerr := os.ReadFile(committedPath)
	if rerr != nil {
		t.Fatalf("read generated policy_gen.go: %v", rerr)
	}
	genSum := sha256.Sum256(committed)
	if genHex := hex.EncodeToString(genSum[:]); genHex != pinnedD4GenGoSHA256 {
		t.Fatalf("generated policy_gen.go SHA-256 mismatch: got=%s want=%s", genHex, pinnedD4GenGoSHA256)
	}

	// Mandatory pinned compiler check and byte-for-byte regeneration check using go.mod's pinned faric.
	modCmd := exec.Command("go", "list", "-mod=readonly", "-m", "-f", "{{.Path}}@{{.Version}}", "github.com/WillBeebe/fari/wire")
	modCmd.Env = d4GoCmdEnvNoWork()
	modOut, merr := modCmd.CombinedOutput()
	if merr != nil {
		t.Fatalf("verify pinned fari compiler module failed: %v\n%s", merr, modOut)
	}
	if gotMod := strings.TrimSpace(string(modOut)); gotMod != pinnedD4CompilerModule {
		t.Fatalf("fari compiler module mismatch: got=%q want=%q", gotMod, pinnedD4CompilerModule)
	}

	chkCmd := exec.Command("go", "run", "-mod=readonly", "github.com/WillBeebe/fari/wire/cmd/faric", "check", "-experimental-app", "policy.fari")
	chkCmd.Env = d4GoCmdEnvNoWork()
	if chkOut, cerr := chkCmd.CombinedOutput(); cerr != nil {
		t.Fatalf("pinned faric check policy.fari failed: %v\n%s", cerr, chkOut)
	}

	genCmd := exec.Command("go", "run", "-mod=readonly", "github.com/WillBeebe/fari/wire/cmd/faric", "app", "-experimental-app", "-profile", "go", "-target", "go_lib", "-package", "d4policy", "-o", "-", "policy.fari")
	genCmd.Env = d4GoCmdEnvNoWork()
	compiled, cerr := genCmd.Output()
	if cerr != nil {
		t.Fatalf("mandatory pinned faric app recompile failed: %v", cerr)
	}
	if !bytes.Equal(compiled, committed) {
		t.Fatalf("d4/internal/d4policy/policy_gen.go drifts from pinned faric app output (run go generate ./cogitamus/ada/voice/d4/...)")
	}

	// Verify historical pre-migration Fari 4 blobs directly against git commit 091f2fb when present.
	verifyD4HeadBlobSHA256(t, headFari4D4Commit, "cogitamus/ada/voice/d4/policy.fari", headFari4D4SourceSHA)
	verifyD4HeadBlobSHA256(t, headFari4D4Commit, "cogitamus/ada/voice/d4/internal/d4policy/policy_gen.go", headFari4D4GenGoSHA256)

	// 1. IsApprovedStyle exhaustive Go-vs-Fari equivalence corpus (styles 0..105 x flags),
	// verifying checked range errors (101..105) separately from in-range Ok(false) (5..100).
	approvedCount := 0
	for styleID := 0; styleID <= 105; styleID++ {
		inRange := styleID <= maxPolicyStyleID
		for _, trait := range []bool{false, true} {
			for _, mimic := range []bool{false, true} {
				recordedWant := styleID >= 0 && styleID <= 4 && !trait && !mimic
				want := isApprovedStyleRef(styleID, trait, mimic)
				gotGo := IsApprovedStyle(styleID, trait, mimic)
				gotEval, eerr := evalIsApprovedStyle(styleID, trait, mimic)
				gotDirect := d4policy.IsApprovedStyle(uint64(styleID), trait, mimic)
				gotFari, ferr := d4policy.TryIsApprovedStyle(uint64(styleID), trait, mimic)
				if ferr != nil || gotDirect != gotFari || gotFari.Ok != inRange {
					t.Fatalf("IsApprovedStyle range status mismatch (%d,%v,%v): direct=%+v fari=%+v ferr=%v wantOK=%v",
						styleID, trait, mimic, gotDirect, gotFari, ferr, inRange)
				}
				if inRange {
					if eerr != nil || gotEval != want || gotFari.Val != want || gotGo != want || gotFari.Val != recordedWant {
						t.Fatalf("IsApprovedStyle in-range mismatch (%d,%v,%v): go=%v eval=(%v,%v) fari=%+v want=%v recorded=%v",
							styleID, trait, mimic, gotGo, gotEval, eerr, gotFari, want, recordedWant)
					}
				} else {
					if eerr == nil || gotEval || gotGo || gotFari.Err.Tag != "StyleIDOutOfRange" {
						t.Fatalf("IsApprovedStyle out-of-range mismatch (%d,%v,%v): go=%v eval=(%v,%v) fari=%+v",
							styleID, trait, mimic, gotGo, gotEval, eerr, gotFari)
					}
				}
				if gotGo {
					approvedCount++
				}
			}
		}
	}
	if approvedCount != 5 {
		t.Fatalf("IsApprovedStyle must approve strictly 5 states (styleID 0..4 without flags), got %d", approvedCount)
	}
	// Checked negative/out-of-range vs normal in-range false checks on IsApprovedStyle.
	if ok, eerr := evalIsApprovedStyle(-1, false, false); ok || eerr == nil || IsApprovedStyle(-1, false, false) {
		t.Fatalf("negative style_id must return checked error and fail closed, got (%v, %v)", ok, eerr)
	}
	if ok, eerr := evalIsApprovedStyle(math.MinInt, false, false); ok || eerr == nil || IsApprovedStyle(math.MinInt, false, false) {
		t.Fatalf("MinInt style_id must return checked error and fail closed, got (%v, %v)", ok, eerr)
	}
	if ok, eerr := evalIsApprovedStyle(100, false, false); ok || eerr != nil {
		t.Fatalf("style_id=100 must be in-range false with nil err, got (%v, %v)", ok, eerr)
	}
	if ok, eerr := evalIsApprovedStyle(101, false, false); ok || eerr == nil || IsApprovedStyle(101, false, false) {
		t.Fatalf("style_id=101 must return StyleIDOutOfRange checked error and fail closed, got (%v, %v)", ok, eerr)
	}

	// 2. OfflineD4Ready & AcceptD4Advancement Go-vs-Fari equivalence corpus (valid + out-of-range).
	for _, clipped := range []int{0, 1, 5} {
		for _, wordErr := range []int{0, 1} {
			for _, extraMS := range []int{0, 12, 40, 41, 100, 60000, 60001} {
				inRangeMS := extraMS <= maxPolicyMillis
				wantOff := offlineD4ReadyRef(clipped, wordErr, extraMS)
				gotOff := OfflineD4Ready(clipped, wordErr, extraMS)
				evalOff, eerr := evalOfflineD4Ready(clipped, wordErr, extraMS)
				directOff := d4policy.OfflineD4Ready(uint64(clipped), uint64(wordErr), uint64(extraMS))
				fariOff, ferr := d4policy.TryOfflineD4Ready(uint64(clipped), uint64(wordErr), uint64(extraMS))
				if ferr != nil || directOff != fariOff || fariOff.Ok != inRangeMS {
					t.Fatalf("OfflineD4Ready range status mismatch (%d,%d,%d): direct=%+v fari=%+v ferr=%v wantOK=%v",
						clipped, wordErr, extraMS, directOff, fariOff, ferr, inRangeMS)
				}
				if inRangeMS && (eerr != nil || evalOff != wantOff || fariOff.Val != wantOff || gotOff != wantOff) {
					t.Fatalf("OfflineD4Ready in-range mismatch (%d,%d,%d): go=%v eval=(%v,%v) fari=%+v want=%v",
						clipped, wordErr, extraMS, gotOff, evalOff, eerr, fariOff, wantOff)
				}
				if !inRangeMS && (eerr == nil || evalOff || gotOff || fariOff.Err.Tag != "MillisOutOfRange") {
					t.Fatalf("OfflineD4Ready out-of-range mismatch (%d,%d,%d): go=%v eval=(%v,%v) fari=%+v",
						clipped, wordErr, extraMS, gotOff, evalOff, eerr, fariOff)
				}

				for _, listeners := range []int{0, 1, 2, 3, 5, maxPolicyCount, maxPolicyCount + 1} {
					inRangeAll := inRangeMS && listeners <= maxPolicyCount
					for _, wins := range []int{0, 15, 16, 20, 24} {
						want := acceptD4AdvancementRef(clipped, wordErr, extraMS, listeners, wins)
						gotGo := AcceptD4Advancement(clipped, wordErr, extraMS, listeners, wins)
						gotEval, aerrEval := evalAcceptD4Advancement(clipped, wordErr, extraMS, listeners, wins)
						gotDirect := d4policy.AcceptD4Advancement(
							uint64(clipped), uint64(wordErr), uint64(extraMS),
							uint64(listeners), uint64(wins),
						)
						gotFari, aerr := d4policy.TryAcceptD4Advancement(
							uint64(clipped), uint64(wordErr), uint64(extraMS),
							uint64(listeners), uint64(wins),
						)
						if aerr != nil || gotDirect != gotFari || gotFari.Ok != inRangeAll {
							t.Fatalf("AcceptD4Advancement range status mismatch (%d,%d,%d,%d,%d): direct=%+v fari=%+v aerr=%v wantOK=%v",
								clipped, wordErr, extraMS, listeners, wins, gotDirect, gotFari, aerr, inRangeAll)
						}
						if inRangeAll && (aerrEval != nil || gotEval != want || gotFari.Val != want || gotGo != want) {
							t.Fatalf("AcceptD4Advancement in-range mismatch (%d,%d,%d,%d,%d): go=%v eval=(%v,%v) fari=%+v want=%v",
								clipped, wordErr, extraMS, listeners, wins, gotGo, gotEval, aerrEval, gotFari, want)
						}
						if !inRangeAll {
							wantTag := "CountOutOfRange"
							if !inRangeMS {
								wantTag = "MillisOutOfRange"
							}
							if aerrEval == nil || gotEval || gotGo || gotFari.Err.Tag != wantTag {
								t.Fatalf("AcceptD4Advancement out-of-range mismatch (%d,%d,%d,%d,%d): go=%v eval=(%v,%v) fari=%+v wantTag=%q",
									clipped, wordErr, extraMS, listeners, wins, gotGo, gotEval, aerrEval, gotFari, wantTag)
							}
						}
					}
				}
			}
		}
	}

	// Explicit gate boundary checks separating normal false from range/sign errors.
	if ok, eerr := evalAcceptD4Advancement(0, 0, 10, 2, 24); ok || eerr != nil {
		t.Fatalf("listeners=2 must be in-range false with nil err, got (%v, %v)", ok, eerr)
	}
	if ok, eerr := evalAcceptD4Advancement(0, 0, 41, 3, 18); ok || eerr != nil {
		t.Fatalf("extra_gen_ms=41 must be in-range false with nil err, got (%v, %v)", ok, eerr)
	}
	if ok, eerr := evalAcceptD4Advancement(0, 0, 60001, 3, 18); ok || eerr == nil {
		t.Fatalf("extra_gen_ms=60001 must return MillisOutOfRange checked error, got (%v, %v)", ok, eerr)
	}
	if !AcceptD4Advancement(0, 0, 40, 3, 16) {
		t.Fatal("AcceptD4Advancement should accept exact boundary (0 clip, 0 err, 40ms, 3 listeners, 16/24)")
	}
	if ok, eerr := evalAcceptD4Advancement(-1, 0, 10, 3, 20); ok || eerr == nil || AcceptD4Advancement(-1, 0, 10, 3, 20) {
		t.Fatalf("negative clipped_samples must return checked error and fail closed, got (%v, %v)", ok, eerr)
	}
	if ok, eerr := evalAcceptD4Advancement(0, 0, -5, 3, 20); ok || eerr == nil || AcceptD4Advancement(0, 0, -5, 3, 20) {
		t.Fatalf("negative extra_gen_ms must return checked error and fail closed, got (%v, %v)", ok, eerr)
	}
	if res := d4policy.AcceptD4Advancement(0, 0, 10, 3, uint64(maxPolicyCount+1)); res.Ok || res.Err.Tag != "CountOutOfRange" {
		t.Fatalf("majority_wins > max must return Err(CountOutOfRange), got %+v", res)
	}

	// 3. HEAD-derived Fari 4 3-state (ok_true=1, ok_false=0, range_err=2) parity check.
	// Provenance header cryptographically binds HEAD commit 091f2fb source & generated hashes.
	h := sha256.New()
	fmt.Fprintf(h, "provenance:%s:%s:%s\n", headFari4D4Commit, headFari4D4SourceSHA, headFari4D4GenGoSHA256)
	rng := rand.New(rand.NewPCG(0x41646156, 0x44344558))
	var okTrue, okFalse, rangeErrs int
	recordD4Tri := func(label string, pubBool, evalOK bool, evalErr error, directRes, tryRes d4policy.F5Result[bool, d4policy.RangeError], trapErr error) {
		if trapErr != nil {
			t.Fatalf("%s unexpected trap error: %v", label, trapErr)
		}
		if directRes != tryRes {
			t.Fatalf("%s direct/Try result mismatch: direct=%+v try=%+v", label, directRes, tryRes)
		}
		if !tryRes.Ok {
			if tryRes.Err.Tag == "" || evalErr == nil || evalOK || pubBool {
				t.Fatalf("%s range-error parity mismatch: pub=%v eval=(%v,%v) res=%+v", label, pubBool, evalOK, evalErr, tryRes)
			}
			rangeErrs++
			h.Write([]byte{2})
			return
		}
		if evalErr != nil || evalOK != tryRes.Val || pubBool != tryRes.Val {
			t.Fatalf("%s in-range parity mismatch: pub=%v eval=(%v,%v) res=%+v", label, pubBool, evalOK, evalErr, tryRes)
		}
		if tryRes.Val {
			okTrue++
			h.Write([]byte{1})
		} else {
			okFalse++
			h.Write([]byte{0})
		}
	}
	for styleID := 0; styleID <= 105; styleID++ {
		for _, trait := range []bool{false, true} {
			for _, mimic := range []bool{false, true} {
				evalS, errEvalS := evalIsApprovedStyle(styleID, trait, mimic)
				tryS, errS := d4policy.TryIsApprovedStyle(uint64(styleID), trait, mimic)
				recordD4Tri("style_sweep", IsApprovedStyle(styleID, trait, mimic), evalS, errEvalS, d4policy.IsApprovedStyle(uint64(styleID), trait, mimic), tryS, errS)
			}
		}
	}
	for _, clipped := range []int{0, 1, 1000000000, 1000000001} {
		for _, we := range []int{0, 1, 1000000000, 1000000001} {
			for _, ms := range []int{0, 40, 41, 60000, 60001} {
				evalO, errEvalO := evalOfflineD4Ready(clipped, we, ms)
				tryO, errO := d4policy.TryOfflineD4Ready(uint64(clipped), uint64(we), uint64(ms))
				recordD4Tri("offline_grid", OfflineD4Ready(clipped, we, ms), evalO, errEvalO, d4policy.OfflineD4Ready(uint64(clipped), uint64(we), uint64(ms)), tryO, errO)
				for _, l := range []int{0, 2, 3, 1000000000, 1000000001} {
					for _, w := range []int{0, 15, 16, 24, 1000000000, 1000000001} {
						evalA, errEvalA := evalAcceptD4Advancement(clipped, we, ms, l, w)
						tryA, errA := d4policy.TryAcceptD4Advancement(uint64(clipped), uint64(we), uint64(ms), uint64(l), uint64(w))
						recordD4Tri("adv_grid", AcceptD4Advancement(clipped, we, ms, l, w), evalA, errEvalA, d4policy.AcceptD4Advancement(uint64(clipped), uint64(we), uint64(ms), uint64(l), uint64(w)), tryA, errA)
					}
				}
			}
		}
	}
	pickStyle := func() int {
		switch rng.IntN(3) {
		case 0:
			return rng.IntN(6)
		case 1:
			return 98 + rng.IntN(6)
		default:
			return rng.IntN(120)
		}
	}
	pickCount := func() int {
		switch rng.IntN(4) {
		case 0:
			return 0
		case 1:
			return 999999999 + rng.IntN(4)
		default:
			return rng.IntN(30)
		}
	}
	pickMillis := func() int {
		switch rng.IntN(4) {
		case 0:
			return 39 + rng.IntN(4)
		case 1:
			return 59999 + rng.IntN(4)
		default:
			return rng.IntN(65000)
		}
	}
	for i := 0; i < 1000; i++ {
		st, tr, mi := pickStyle(), rng.IntN(2) == 1, rng.IntN(2) == 1
		evalS, errEvalS := evalIsApprovedStyle(st, tr, mi)
		tryS, errS := d4policy.TryIsApprovedStyle(uint64(st), tr, mi)
		recordD4Tri("rand_style", IsApprovedStyle(st, tr, mi), evalS, errEvalS, d4policy.IsApprovedStyle(uint64(st), tr, mi), tryS, errS)

		cl, we, ms := pickCount(), pickCount(), pickMillis()
		evalO, errEvalO := evalOfflineD4Ready(cl, we, ms)
		tryO, errO := d4policy.TryOfflineD4Ready(uint64(cl), uint64(we), uint64(ms))
		recordD4Tri("rand_off", OfflineD4Ready(cl, we, ms), evalO, errEvalO, d4policy.OfflineD4Ready(uint64(cl), uint64(we), uint64(ms)), tryO, errO)

		cl2, we2, ms2, li, wi := pickCount(), pickCount(), pickMillis(), pickCount(), pickCount()
		evalA, errEvalA := evalAcceptD4Advancement(cl2, we2, ms2, li, wi)
		tryA, errA := d4policy.TryAcceptD4Advancement(uint64(cl2), uint64(we2), uint64(ms2), uint64(li), uint64(wi))
		recordD4Tri("rand_adv", AcceptD4Advancement(cl2, we2, ms2, li, wi), evalA, errEvalA, d4policy.AcceptD4Advancement(uint64(cl2), uint64(we2), uint64(ms2), uint64(li), uint64(wi)), tryA, errA)
	}
	if okTrue != pinnedHeadD4OKTrue || okFalse != pinnedHeadD4OKFalse || rangeErrs != pinnedHeadD4RangeErr {
		t.Fatalf("HEAD Fari 4 vs Fari 5 D4 3-state counts mismatch: got=(okTrue=%d,okFalse=%d,rangeErr=%d) want=(%d,%d,%d)",
			okTrue, okFalse, rangeErrs, pinnedHeadD4OKTrue, pinnedHeadD4OKFalse, pinnedHeadD4RangeErr)
	}
	if gotHeadDigest := hex.EncodeToString(h.Sum(nil)); gotHeadDigest != pinnedHeadFari4D4TriSHA {
		t.Fatalf("HEAD Fari 4 vs Fari 5 D4 3-state reference corpus drift: got=%s want=%s", gotHeadDigest, pinnedHeadFari4D4TriSHA)
	}
}

func TestStyleControlRangesAnd64SpecialistsPreserved(t *testing.T) {
	specs := voice.AllSpecialists()
	if len(specs) != voice.TotalSpecialists || voice.TotalSpecialists != 64 {
		t.Fatalf("expected 64 browser voice specialists preserved, got %d", len(specs))
	}

	ranges := StyleControlRanges()
	if len(ranges) != 5 {
		t.Fatalf("expected 5 style control ranges (neutral + 4 styles), got %d", len(ranges))
	}
	axes := voice.AxisSpecs()
	f0Axis := axes[0]

	seenStyles := make(map[DeliveryStyle]bool, 5)
	for _, r := range ranges {
		seenStyles[r.Style] = true
		if !r.PreservePhraseContinuity {
			t.Fatalf("style %s must preserve phrase continuity", r.Style)
		}
		if r.PaceMultiplier.Min > r.PaceMultiplier.Target || r.PaceMultiplier.Target > r.PaceMultiplier.Max {
			t.Fatalf("style %s invalid pace bounds: %+v", r.Style, r.PaceMultiplier)
		}
		if r.PitchMovementSemitones.Min > r.PitchMovementSemitones.Target || r.PitchMovementSemitones.Target > r.PitchMovementSemitones.Max {
			t.Fatalf("style %s invalid pitch movement bounds: %+v", r.Style, r.PitchMovementSemitones)
		}
		if r.F0RangeHz.Min < f0Axis.Min || r.F0RangeHz.Max > f0Axis.Max || r.F0RangeHz.Min >= r.F0RangeHz.Max {
			t.Fatalf("style %s F0 range %+v outside physical axis [%v,%v]", r.Style, r.F0RangeHz, f0Axis.Min, f0Axis.Max)
		}
		if r.EmphasisDB.Min > r.EmphasisDB.Target || r.EmphasisDB.Target > r.EmphasisDB.Max {
			t.Fatalf("style %s invalid emphasis bounds: %+v", r.Style, r.EmphasisDB)
		}
		if r.ClausePauseMS.Min > r.ClausePauseMS.Target || r.ClausePauseMS.Target > r.ClausePauseMS.Max {
			t.Fatalf("style %s invalid clause pause bounds: %+v", r.Style, r.ClausePauseMS)
		}
		if r.SibilantDeEssHeadroomDB.Min > r.SibilantDeEssHeadroomDB.Target || r.SibilantDeEssHeadroomDB.Target > r.SibilantDeEssHeadroomDB.Max {
			t.Fatalf("style %s invalid de-essing bounds: %+v", r.Style, r.SibilantDeEssHeadroomDB)
		}
	}
	for _, st := range AllApprovedStyles() {
		if !seenStyles[st] {
			t.Fatalf("missing required style control range: %s", st)
		}
	}
}

func TestCorpus24LinesUnfamiliarNamesAndStrongSibilants(t *testing.T) {
	corpus := BuildD4Corpus()
	if len(corpus) != D4UtteranceCount || D4UtteranceCount != 24 {
		t.Fatalf("expected 24 lines, got %d", len(corpus))
	}

	styleCounts := make(map[DeliveryStyle]int)
	foundNames := make(map[string]bool)
	strongSibilantLines := 0
	hasShimmerPhrase := false

	for _, line := range corpus {
		styleCounts[line.Style]++
		for _, nm := range line.UnfamiliarNames {
			foundNames[nm] = true
		}
		if line.HasStrongSibilants {
			strongSibilantLines++
		}
		full := strings.ToLower(line.ClauseA + " " + line.ClauseB)
		if strings.Contains(full, "soft silver strings shimmer smoothly") {
			hasShimmerPhrase = true
		}
		if line.JoinPauseIndex <= 0 || line.JoinPauseIndex+1 >= len(line.Phones) {
			t.Fatalf("line %s has invalid join pause index %d (phones=%d)", line.ClipID, line.JoinPauseIndex, len(line.Phones))
		}
		if line.Phones[line.JoinPauseIndex].Class != voice.PhonePause {
			t.Fatalf("line %s join index is not PhonePause", line.ClipID)
		}
		if !line.Phones[line.JoinPauseIndex-1].Voiced || !line.Phones[line.JoinPauseIndex+1].Voiced {
			t.Fatalf("line %s join boundary must be voiced on both sides for continuity audit", line.ClipID)
		}
	}

	for _, st := range ApprovedExpressiveStyles() {
		if styleCounts[st] != D4UtterancesPerStyle {
			t.Fatalf("style %s count = %d, want %d", st, styleCounts[st], D4UtterancesPerStyle)
		}
	}

	requiredNames := []string{"Dvořák", "Szymanowski", "Krzysztof", "Tchaikovsky", "Oaxaca", "Nectere"}
	for _, nm := range requiredNames {
		if !foundNames[nm] {
			t.Fatalf("required unfamiliar name %q missing from D4 24-line corpus", nm)
		}
	}
	if !hasShimmerPhrase {
		t.Fatal("expected strong-sibilant phrase 'soft silver strings shimmer smoothly' in D4 corpus")
	}
	if strongSibilantLines < 12 {
		t.Fatalf("expected broad strong-sibilant coverage across corpus, got %d lines", strongSibilantLines)
	}
}

func TestC3ContextPacketAndStyleSafetyFallback(t *testing.T) {
	// 1. Verify C3 ContextPacket DialogueAct mapping resolves to approved styles.
	actCases := []struct {
		act  c3.DialogueAct
		want DeliveryStyle
	}{
		{c3.DialogueActCorrection, StyleCorrection},
		{c3.DialogueActQuestion, StyleCuriosity},
		{c3.DialogueActClarification, StyleCuriosity},
		{c3.DialogueActObligationFollowup, StyleReassurance},
		{c3.DialogueActAnswer, StyleEncouragement},
		{c3.DialogueActContinuation, StyleEncouragement},
	}
	for _, tc := range actCases {
		pkt := c3.ContextPacket{
			SessionID:   "d4_sess_ctx",
			Epoch:       1,
			DialogueAct: tc.act,
		}
		res := ResolveDeliveryStyle(DeliveryRequest{ContextPacket: &pkt})
		if !res.FariApproved || res.FallbackApplied || res.EffectiveStyle != tc.want {
			t.Fatalf("C3 dialogue act %q resolved to %+v, want approved %q", tc.act, res, tc.want)
		}
	}

	// 2. Verify unknown styles, personal-trait inference, and mimicry fall back to
	// exact neutral controls while preserving clause-join phrase continuity!
	corpus := BuildD4Corpus()
	audit, err := RunFallbackSafetyAudit(corpus, 77)
	if err != nil {
		t.Fatalf("RunFallbackSafetyAudit error: %v", err)
	}
	if !audit.AllPassed || audit.PassedCases != audit.TotalCases || audit.TotalCases < 5 {
		t.Fatalf("fallback safety audit failed: passed %d/%d (%+v)", audit.PassedCases, audit.TotalCases, audit.Cases)
	}
	for _, c := range audit.Cases {
		if c.Resolution.FariApproved {
			t.Fatalf("case %s should NOT be Fari-approved", c.CaseID)
		}
		if c.Resolution.EffectiveStyle != StyleNeutral || !c.Resolution.FallbackApplied {
			t.Fatalf("case %s did not fall back to StyleNeutral: %+v", c.CaseID, c.Resolution)
		}
		if !c.MatchedNeutralWAV {
			t.Fatalf("case %s fallback WAV %s != neutral WAV %s", c.CaseID, c.FallbackWAVSHA256, c.NeutralWAVSHA256)
		}
		if !c.ContinuityPreserved {
			t.Fatalf("case %s lost phrase continuity (f0=%.2f Hz, eng=%.2f dB)",
				c.CaseID, c.ClauseJoinF0JumpHz, c.ClauseJoinEnergyDB)
		}
	}

	// Verify explicit trait-name and persona-name triggers also fail closed.
	traitRes := ResolveDeliveryStyle(DeliveryRequest{ExplicitStyle: "infer_user_age_warm"})
	if traitRes.FariApproved || traitRes.EffectiveStyle != StyleNeutral || !strings.Contains(traitRes.RejectReason, "personal_trait_inference_forbidden") {
		t.Fatalf("expected trait inference rejection, got %+v", traitRes)
	}
	personaRes := ResolveDeliveryStyle(DeliveryRequest{
		ExplicitStyle:    string(StyleCuriosity),
		RequestedPersona: "named_narrator",
	})
	if personaRes.FariApproved || personaRes.EffectiveStyle != StyleNeutral || !strings.Contains(personaRes.RejectReason, "named_person_mimicry_forbidden") {
		t.Fatalf("expected named persona mimicry rejection, got %+v", personaRes)
	}

	// Verify D3 PredictorSnapshot is never mutated by PlanStyledUtterance.
	baseSnap := d3.DefaultPredictorSnapshot(123)
	baseHash := baseSnap.StateHash()
	_, err = PlanStyledUtterance(corpus[0], ResolveDeliveryStyle(DeliveryRequest{ExplicitStyle: "encouragement"}), baseSnap, voice.MillionWordFallback())
	if err != nil {
		t.Fatalf("PlanStyledUtterance error: %v", err)
	}
	if baseSnap.StateHash() != baseHash {
		t.Fatal("PlanStyledUtterance mutated caller's d3.PredictorSnapshot")
	}
}

func TestRunD4FullStudyAndHonestInconclusiveDecision(t *testing.T) {
	res1, art1, err := RunD4(42, "d4-rev-1")
	if err != nil {
		t.Fatalf("RunD4(42) error: %v", err)
	}
	res2, _, err := RunD4(42, "d4-rev-1")
	if err != nil {
		t.Fatalf("second RunD4(42) error: %v", err)
	}

	// Determinism check across runs.
	if len(res1.Utterances) != D4UtteranceCount || len(res2.Utterances) != D4UtteranceCount {
		t.Fatalf("expected 24 utterances, got %d and %d", len(res1.Utterances), len(res2.Utterances))
	}
	for i := range res1.Utterances {
		u1, u2 := res1.Utterances[i], res2.Utterances[i]
		if u1.NeutralWAVSHA256 != u2.NeutralWAVSHA256 || u1.ExpressiveWAVSHA256 != u2.ExpressiveWAVSHA256 {
			t.Fatalf("non-deterministic WAV digest on %s", u1.ClipID)
		}
		if u1.NeutralWAVSHA256 == u1.ExpressiveWAVSHA256 {
			t.Fatalf("expressive WAV must differ from neutral control on %s (%s)", u1.ClipID, u1.Style)
		}
		if u1.LoudnessDeltaDB >= MaxAllowedLoudnessDeltaDB {
			t.Fatalf("loudness mismatch on %s: %.4f dB >= %.2f dB", u1.ClipID, u1.LoudnessDeltaDB, MaxAllowedLoudnessDeltaDB)
		}
		if math.Abs(u1.NeutralLoudnessDBFS-voice.TargetLoudnessDBFS) >= 0.1 ||
			math.Abs(u1.ExpressiveLoudnessDBFS-voice.TargetLoudnessDBFS) >= 0.1 {
			t.Fatalf("utterance %s loudness off target -20 dBFS: neutral=%.3f expressive=%.3f",
				u1.ClipID, u1.NeutralLoudnessDBFS, u1.ExpressiveLoudnessDBFS)
		}
		if u1.ActiveSpecialists != voice.TotalSpecialists {
			t.Fatalf("utterance %s active specialists = %d, want 64", u1.ClipID, u1.ActiveSpecialists)
		}
	}

	// Hard acoustic, clipping, intelligibility, and generation-time gates.
	if res1.TotalClippedSamples != 0 {
		t.Fatalf("expected 0 clipped samples, got %d", res1.TotalClippedSamples)
	}
	if res1.TotalCriticalWordErrors != 0 {
		t.Fatalf("expected 0 critical-word errors, got %d", res1.TotalCriticalWordErrors)
	}
	if res1.MaxLoudnessDeltaDB >= MaxAllowedLoudnessDeltaDB {
		t.Fatalf("max loudness delta %.4f dB >= 0.1 dB", res1.MaxLoudnessDeltaDB)
	}
	if res1.ExtraMedianGenModelMS > float64(MaxExtraMedianGenMS) {
		t.Fatalf("extra median generation time %.2f ms > %d ms limit", res1.ExtraMedianGenModelMS, MaxExtraMedianGenMS)
	}

	// Separate Harshness & Fatigue reports verification.
	if res1.Harshness.Axis == res1.Fatigue.Axis || res1.Harshness.Axis == "" || res1.Fatigue.Axis == "" {
		t.Fatalf("harshness (%q) and fatigue (%q) must be reported on separate axes", res1.Harshness.Axis, res1.Fatigue.Axis)
	}
	if res1.Harshness.DeEssingSibilantReductionDB <= 0 {
		t.Fatalf("expected expressive sibilant de-essing to reduce sibilant-to-voiced ratio, got %.3f dB",
			res1.Harshness.DeEssingSibilantReductionDB)
	}
	if !res1.Fatigue.AllWithinNonCaricatureBounds {
		t.Fatalf("expressive delivery exceeded non-caricature fatigue bounds: maxSpan=%.2f st, maxDynRange=%.2f dB",
			res1.Fatigue.ExpressiveMaxF0SpanST, res1.Fatigue.ExpressiveMaxDynamicRangeDB)
	}
	if len(res1.Harshness.PerStyleExpressive) != 4 || len(res1.Fatigue.PerStyleExpressive) != 4 {
		t.Fatalf("expected per-style breakdowns for all 4 styles in both harshness and fatigue reports")
	}

	// Fallback & D3 continuity verification.
	if !res1.FallbackAudit.AllPassed {
		t.Fatalf("fallback audit failed: %+v", res1.FallbackAudit)
	}
	if !res1.D3Continuity.ZeroLeakedMutations || !res1.D3Continuity.FallbackControllerOK || res1.D3Continuity.ActiveSpecialists != 64 {
		t.Fatalf("D3 continuity check failed: %+v", res1.D3Continuity)
	}

	// Honest pending 3-listener screen & inconclusive decision check.
	if res1.ListenerScreen.RequiredListeners != 3 || res1.ListenerScreen.CompletedListeners != 0 || res1.ListenerScreen.Status != "pending" {
		t.Fatalf("unexpected listener screen status: %+v", res1.ListenerScreen)
	}
	if !res1.OfflineFariReady {
		t.Fatal("expected OfflineFariReady == true when offline gates pass")
	}
	if res1.FariAdvancementAccepted {
		t.Fatal("FariAdvancementAccepted MUST be false while 3 human listeners are pending")
	}
	if res1.Decision != replay.DecisionInconclusive || art1.Summary.Decision != replay.DecisionInconclusive {
		t.Fatalf("expected honest decision %q while listeners pending, got result=%q summary=%q",
			replay.DecisionInconclusive, res1.Decision, art1.Summary.Decision)
	}
	if len(res1.BlindPairs) != D4UtteranceCount {
		t.Fatalf("expected 24 blind listening pairs, got %d", len(res1.BlindPairs))
	}
	abCount, baCount := 0, 0
	for _, bp := range res1.BlindPairs {
		if bp.Order == "AB" {
			abCount++
		} else if bp.Order == "BA" {
			baCount++
		} else {
			t.Fatalf("unexpected blind pair order %q", bp.Order)
		}
		if !bp.TieAllowed || bp.ListenerPreference != "pending" {
			t.Fatalf("blind pair %s must allow ties and mark preference pending: %+v", bp.ClipID, bp)
		}
		if bp.LoudnessDeltaDB >= MaxAllowedLoudnessDeltaDB {
			t.Fatalf("blind pair %s loudness mismatch %.4f dB", bp.ClipID, bp.LoudnessDeltaDB)
		}
	}
	if abCount == 0 || baCount == 0 {
		t.Fatalf("blind pair order should be randomized across AB (%d) and BA (%d)", abCount, baCount)
	}

	t.Logf("D4 summary: decision=%s offline_ready=%v fari_advance=%v extra_gen_ms=%.2f max_loudness_delta_db=%.4f clipped=%d word_err=%d deess_reduction_db=%.2f max_f0_span_st=%.2f max_dyn_range_db=%.2f fallbacks=%d/%d",
		res1.Decision, res1.OfflineFariReady, res1.FariAdvancementAccepted,
		res1.ExtraMedianGenModelMS, res1.MaxLoudnessDeltaDB,
		res1.TotalClippedSamples, res1.TotalCriticalWordErrors,
		res1.Harshness.DeEssingSibilantReductionDB,
		res1.Fatigue.ExpressiveMaxF0SpanST, res1.Fatigue.ExpressiveMaxDynamicRangeDB,
		res1.FallbackAudit.PassedCases, res1.FallbackAudit.TotalCases)
}

func TestD4ArtifactWriteReadAndRedaction(t *testing.T) {
	_, art, err := RunD4(99, "d4-redaction-test")
	if err != nil {
		t.Fatalf("RunD4 error: %v", err)
	}

	outDir := filepath.Join(t.TempDir(), "results", "D4", "d4-seed99")
	if err := replay.WriteArtifactDir(outDir, art); err != nil {
		t.Fatalf("WriteArtifactDir failed (redaction or write error): %v", err)
	}

	loaded, err := replay.ReadArtifactDir(outDir)
	if err != nil {
		t.Fatalf("ReadArtifactDir failed: %v", err)
	}
	if loaded.Manifest.ExperimentID != "D4" || loaded.Summary.Decision != replay.DecisionInconclusive {
		t.Fatalf("loaded artifact metadata mismatch: exp=%s decision=%s", loaded.Manifest.ExperimentID, loaded.Summary.Decision)
	}
	if len(loaded.Rows) != D4UtteranceCount*2 {
		t.Fatalf("expected %d redacted rows, got %d", D4UtteranceCount*2, len(loaded.Rows))
	}

	// Verify report.md includes separate Harshness and Fatigue sections and zero home paths.
	if !strings.Contains(loaded.ReportMarkdown, "## D4 Harshness Report (Reported Separately from Fatigue)") {
		t.Fatal("report.md missing separate Harshness report section")
	}
	if !strings.Contains(loaded.ReportMarkdown, "## D4 Fatigue Report (Reported Separately from Harshness)") {
		t.Fatal("report.md missing separate Fatigue report section")
	}
	if strings.Contains(strings.ToLower(loaded.ReportMarkdown), "/home/") {
		t.Fatal("report.md leaked a /home/ path")
	}

	// Verify raw prose / line transcripts never appear in rows.jsonl.
	rowsBytes, err := os.ReadFile(filepath.Join(outDir, "rows.jsonl"))
	if err != nil {
		t.Fatalf("read rows.jsonl: %v", err)
	}
	rowsText := strings.ToLower(string(rowsBytes))
	for _, forbidden := range []string{"shimmer smoothly", "dvořák", "szymanowski", "/home/"} {
		if strings.Contains(rowsText, forbidden) {
			t.Fatalf("rows.jsonl leaked forbidden text %q", forbidden)
		}
	}
}
