package voice

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/WillBeebe/catena-labs/cogitamus/ada/replay"
	"github.com/WillBeebe/catena-labs/cogitamus/ada/voice/internal/voicepolicy"
	"github.com/WillBeebe/fari/wire/million"
)

const (
	pinnedFariCompilerModule   = "github.com/WillBeebe/fari/wire@v0.0.0-20261224061007-f0b860dd2fc2"
	pinnedVoiceSourceSHA256    = "99df568d35146976f3e7a944ee4b5d217fa008894a2bc2c089b70ad96ed308a5"
	pinnedVoiceIfaceDigest     = "0df437869d78273863dd2706927fbe71a4e7c3a3400862146ce1150aa682ed7b"
	pinnedVoicePlanDigest      = "05c2e0d00925d174ee3ac046bf65f7bc48e9df17b186dca3a7cbe6369e2839e5"
	pinnedVoiceGenGoSHA256     = "a4737bde79d4078e6279ab2f06d3658b9613f39bbdc2735bbc4e3a77952b21ea"
	headFari4VoiceCommit       = "091f2fba48e242e87b378597a6c646967b0fc758"
	headFari4VoiceSourceSHA    = "e6f0b4911f2ea5949016df4596350b6aef252cabda13d670d7fbbb028ba156c9"
	headFari4VoiceGenGoSHA256  = "da16e2577a23636ebd4f98f4b342d3e5bdb300e42fac88635b74b01fa4e551d5"
	pinnedHeadFari4VoiceTriSHA = "5e71ddfa2160db33c0875e3db585aaa18dca5f81cf8508cb6f6ea9987bd8bc0c"
	pinnedHeadVoiceOKTrue      = 63
	pinnedHeadVoiceOKFalse     = 3419
	pinnedHeadVoiceRangeErr    = 9590
)

func goCmdEnvNoWork() []string {
	env := make([]string, 0, len(os.Environ())+1)
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GOWORK=") {
			env = append(env, kv)
		}
	}
	return append(env, "GOWORK=off")
}

func verifyHeadBlobSHA256(t *testing.T, commit, relPath, wantSHA string) {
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
		t.Fatal("policy.fari must start with 'fari 5'")
	}
	sum := sha256.Sum256(src)
	fileSHA := hex.EncodeToString(sum[:])
	if fileSHA != voicepolicy.FariSourceDigest || fileSHA != PolicySourceSHA256() {
		t.Fatalf("policy.fari SHA-256 mismatch: file=%s generated=%s wrapper=%s (run go generate ./cogitamus/ada/voice/...)",
			fileSHA, voicepolicy.FariSourceDigest, PolicySourceSHA256())
	}
	if fileSHA != pinnedVoiceSourceSHA256 {
		t.Fatalf("policy.fari pinned SHA-256 mismatch: file=%s pinned=%s", fileSHA, pinnedVoiceSourceSHA256)
	}
	if voicepolicy.FariEdition != "fari 5" || voicepolicy.FariABI != "fari.application/1" ||
		voicepolicy.FariTarget != "go_lib" || voicepolicy.FariCompilerProfile != "ada_voice_policy" ||
		voicepolicy.FariInterfaceDigest != pinnedVoiceIfaceDigest || voicepolicy.FariPlanDigest != pinnedVoicePlanDigest {
		t.Fatalf("Fari 5 metadata/digest pin mismatch: edition=%q abi=%q target=%q profile=%q iface=%q plan=%q",
			voicepolicy.FariEdition, voicepolicy.FariABI, voicepolicy.FariTarget, voicepolicy.FariCompilerProfile,
			voicepolicy.FariInterfaceDigest, voicepolicy.FariPlanDigest)
	}

	committedPath := filepath.Join("internal", "voicepolicy", "policy_gen.go")
	committed, rerr := os.ReadFile(committedPath)
	if rerr != nil {
		t.Fatalf("read generated policy_gen.go: %v", rerr)
	}
	genSum := sha256.Sum256(committed)
	if genHex := hex.EncodeToString(genSum[:]); genHex != pinnedVoiceGenGoSHA256 {
		t.Fatalf("generated policy_gen.go SHA-256 mismatch: got=%s want=%s", genHex, pinnedVoiceGenGoSHA256)
	}

	// Mandatory pinned compiler check and byte-for-byte regeneration check using go.mod's pinned faric.
	modCmd := exec.Command("go", "list", "-mod=readonly", "-m", "-f", "{{.Path}}@{{.Version}}", "github.com/WillBeebe/fari/wire")
	modCmd.Env = goCmdEnvNoWork()
	modOut, merr := modCmd.CombinedOutput()
	if merr != nil {
		t.Fatalf("verify pinned fari compiler module failed: %v\n%s", merr, modOut)
	}
	if gotMod := strings.TrimSpace(string(modOut)); gotMod != pinnedFariCompilerModule {
		t.Fatalf("fari compiler module mismatch: got=%q want=%q", gotMod, pinnedFariCompilerModule)
	}

	chkCmd := exec.Command("go", "run", "-mod=readonly", "github.com/WillBeebe/fari/wire/cmd/faric", "check", "-experimental-app", "policy.fari")
	chkCmd.Env = goCmdEnvNoWork()
	if chkOut, cerr := chkCmd.CombinedOutput(); cerr != nil {
		t.Fatalf("pinned faric check policy.fari failed: %v\n%s", cerr, chkOut)
	}

	genCmd := exec.Command("go", "run", "-mod=readonly", "github.com/WillBeebe/fari/wire/cmd/faric", "app", "-experimental-app", "-profile", "go", "-target", "go_lib", "-package", "voicepolicy", "-o", "-", "policy.fari")
	genCmd.Env = goCmdEnvNoWork()
	compiled, cerr := genCmd.Output()
	if cerr != nil {
		t.Fatalf("mandatory pinned faric app recompile failed: %v", cerr)
	}
	if !bytes.Equal(compiled, committed) {
		t.Fatalf("internal/voicepolicy/policy_gen.go drifts from pinned faric app output (run go generate ./cogitamus/ada/voice/...)")
	}

	// Verify historical pre-migration Fari 4 blobs directly against git commit 091f2fb when present.
	verifyHeadBlobSHA256(t, headFari4VoiceCommit, "cogitamus/ada/voice/policy.fari", headFari4VoiceSourceSHA)
	verifyHeadBlobSHA256(t, headFari4VoiceCommit, "cogitamus/ada/voice/internal/voicepolicy/policy_gen.go", headFari4VoiceGenGoSHA256)

	// 1. AcceptProsodyJoin equivalence corpus (in-range valid checks).
	for _, f0 := range []int{0, 5000, 15000, 15001, 40000} {
		for _, eng := range []int{0, 80, 150, 151} {
			for _, cost := range []int{0, 12, 50, 51} {
				for _, maxCost := range []int{40, 50, 51} {
					for _, clip := range []int{0, 1} {
						for _, wordErr := range []int{0, 1} {
							want := acceptProsodyJoinRef(f0, 15000, eng, 150, cost, maxCost, clip, wordErr)
							gotGo := AcceptProsodyJoin(f0, 15000, eng, 150, cost, maxCost, clip, wordErr)
							gotEval, eerr := evalAcceptProsodyJoin(f0, 15000, eng, 150, cost, maxCost, clip, wordErr)
							gotDirect := voicepolicy.AcceptProsodyJoin(
								uint64(f0), 15000, uint64(eng), 150,
								uint64(cost), uint64(maxCost), uint64(clip), uint64(wordErr),
							)
							gotFari, ferr := voicepolicy.TryAcceptProsodyJoin(
								uint64(f0), 15000, uint64(eng), 150,
								uint64(cost), uint64(maxCost), uint64(clip), uint64(wordErr),
							)
							if ferr != nil || eerr != nil || !gotDirect.Ok || !gotFari.Ok {
								t.Fatalf("in-range prosody join returned unexpected error: ferr=%v eerr=%v direct=%+v fari=%+v", ferr, eerr, gotDirect, gotFari)
							}
							if gotGo != want || gotEval != want || gotDirect.Val != want || gotFari.Val != want {
								t.Fatalf("AcceptProsodyJoin mismatch (f0=%d eng=%d cost=%d maxCost=%d clip=%d we=%d): go=%v eval=%v direct=%v fari=%v want=%v",
									f0, eng, cost, maxCost, clip, wordErr, gotGo, gotEval, gotDirect.Val, gotFari.Val, want)
							}
						}
					}
				}
			}
		}
	}
	// Distinguish checked range errors from normal in-range Ok(false) across D1/D2 domains.
	type prosodyVec struct {
		name                                              string
		f0, maxF0, eng, maxEng, cost, maxCost, clip, word int
		wantOK                                            bool
		wantVal                                           bool
		wantErrTag                                        string
	}
	for _, tc := range []prosodyVec{
		{name: "exact_upper_limits", f0: 15000, maxF0: 15000, eng: 150, maxEng: 150, cost: 50, maxCost: 50, clip: 0, word: 0, wantOK: true, wantVal: true},
		{name: "in_range_false_f0", f0: 15001, maxF0: 15000, eng: 0, maxEng: 150, cost: 10, maxCost: 50, clip: 0, word: 0, wantOK: true, wantVal: false},
		{name: "in_range_false_cost_gt_50", f0: 0, maxF0: 15000, eng: 0, maxEng: 150, cost: 50, maxCost: 51, clip: 0, word: 0, wantOK: true, wantVal: false},
		{name: "range_err_millihz", f0: 1000001, maxF0: 1000001, eng: 0, maxEng: 150, cost: 10, maxCost: 50, clip: 0, word: 0, wantOK: false, wantErrTag: "MilliHzOutOfRange"},
		{name: "range_err_centidb", f0: 0, maxF0: 15000, eng: 10001, maxEng: 10001, cost: 10, maxCost: 50, clip: 0, word: 0, wantOK: false, wantErrTag: "CentiDBOutOfRange"},
		{name: "range_err_millis", f0: 0, maxF0: 15000, eng: 0, maxEng: 150, cost: 60001, maxCost: 50, clip: 0, word: 0, wantOK: false, wantErrTag: "MillisOutOfRange"},
		{name: "range_err_count", f0: 0, maxF0: 15000, eng: 0, maxEng: 150, cost: 10, maxCost: 50, clip: 1000000001, word: 0, wantOK: false, wantErrTag: "CountOutOfRange"},
	} {
		gotGo := AcceptProsodyJoin(tc.f0, tc.maxF0, tc.eng, tc.maxEng, tc.cost, tc.maxCost, tc.clip, tc.word)
		gotEval, evalErr := evalAcceptProsodyJoin(tc.f0, tc.maxF0, tc.eng, tc.maxEng, tc.cost, tc.maxCost, tc.clip, tc.word)
		gotDirect := voicepolicy.AcceptProsodyJoin(uint64(tc.f0), uint64(tc.maxF0), uint64(tc.eng), uint64(tc.maxEng), uint64(tc.cost), uint64(tc.maxCost), uint64(tc.clip), uint64(tc.word))
		gotTry, trapErr := voicepolicy.TryAcceptProsodyJoin(uint64(tc.f0), uint64(tc.maxF0), uint64(tc.eng), uint64(tc.maxEng), uint64(tc.cost), uint64(tc.maxCost), uint64(tc.clip), uint64(tc.word))
		if trapErr != nil || gotDirect != gotTry || gotTry.Ok != tc.wantOK {
			t.Fatalf("prosody vector %s result mismatch: direct=%+v try=%+v trapErr=%v wantOK=%v", tc.name, gotDirect, gotTry, trapErr, tc.wantOK)
		}
		if tc.wantOK {
			if evalErr != nil || gotEval != tc.wantVal || gotTry.Val != tc.wantVal || gotGo != tc.wantVal {
				t.Fatalf("prosody vector %s in-range mismatch: go=%v eval=(%v,%v) try=%+v wantVal=%v", tc.name, gotGo, gotEval, evalErr, gotTry, tc.wantVal)
			}
		} else {
			if evalErr == nil || gotEval || gotGo || gotTry.Err.Tag != tc.wantErrTag {
				t.Fatalf("prosody vector %s range-error mismatch: go=%v eval=(%v,%v) errTag=%q wantTag=%q", tc.name, gotGo, gotEval, evalErr, gotTry.Err.Tag, tc.wantErrTag)
			}
		}
	}
	// Negative signed Go inputs return checked error and fail closed in public Boolean wrapper.
	for _, neg := range [][3]int{{-1, 10, 10}, {0, -1, 10}, {0, 10, -1}, {math.MinInt, 10, 10}} {
		if ok, eerr := evalAcceptProsodyJoin(neg[0], 15000, neg[1], 150, neg[2], 50, 0, 0); ok || eerr == nil {
			t.Fatalf("negative prosody join %v must return checked error, got (%v, %v)", neg, ok, eerr)
		}
		if AcceptProsodyJoin(neg[0], 15000, neg[1], 150, neg[2], 50, 0, 0) {
			t.Fatalf("negative prosody join %v must fail closed", neg)
		}
	}

	// 2. AcceptD1Advancement equivalence corpus.
	for _, listeners := range []int{0, 1, 2, 3, 5} {
		for _, prefs := range []int{0, 15, 16, 20, 24} {
			for _, total := range []int{12, 24} {
				for _, we := range []int{0, 1} {
					for _, clip := range []int{0, 1} {
						for _, cost := range []int{10, 50, 51} {
							want := acceptD1AdvancementRef(listeners, prefs, total, we, clip, cost)
							gotGo := AcceptD1Advancement(listeners, prefs, total, we, clip, cost)
							gotEval, eerr := evalAcceptD1Advancement(listeners, prefs, total, we, clip, cost)
							gotDirect := voicepolicy.AcceptD1Advancement(
								uint64(listeners), uint64(prefs), uint64(total),
								uint64(we), uint64(clip), uint64(cost),
							)
							gotFari, ferr := voicepolicy.TryAcceptD1Advancement(
								uint64(listeners), uint64(prefs), uint64(total),
								uint64(we), uint64(clip), uint64(cost),
							)
							if ferr != nil || eerr != nil || !gotDirect.Ok || !gotFari.Ok {
								t.Fatalf("in-range AcceptD1Advancement unexpected error: ferr=%v eerr=%v direct=%+v fari=%+v", ferr, eerr, gotDirect, gotFari)
							}
							if gotGo != want || gotEval != want || gotDirect.Val != want || gotFari.Val != want {
								t.Fatalf("AcceptD1Advancement mismatch: go=%v eval=%v direct=%v fari=%v want=%v", gotGo, gotEval, gotDirect.Val, gotFari.Val, want)
							}
						}
					}
				}
			}
		}
	}
	if ok, eerr := evalAcceptD1Advancement(2, 24, 24, 0, 0, 10); ok || eerr != nil {
		t.Fatalf("D1 advancement listener_count=2 must be in-range false with nil err, got (%v, %v)", ok, eerr)
	}
	if ok, eerr := evalAcceptD1Advancement(3, 16, 24, 0, 0, 50); !ok || eerr != nil {
		t.Fatalf("D1 advancement exact boundary must pass with nil err, got (%v, %v)", ok, eerr)
	}
	if res := voicepolicy.AcceptD1Advancement(uint64(maxPolicyCount+1), 24, 24, 0, 0, 10); res.Ok || res.Err.Tag != "CountOutOfRange" {
		t.Fatalf("D1 advancement count > max must return Err(CountOutOfRange), got %+v", res)
	}
	if ok, eerr := evalAcceptD1Advancement(maxPolicyCount+1, 24, 24, 0, 0, 10); ok || eerr == nil || AcceptD1Advancement(maxPolicyCount+1, 24, 24, 0, 0, 10) {
		t.Fatalf("D1 advancement out-of-range count must return checked error and fail closed, got (%v, %v)", ok, eerr)
	}
	if ok, eerr := evalAcceptD1Advancement(-1, 24, 24, 0, 0, 10); ok || eerr == nil || AcceptD1Advancement(-1, 24, 24, 0, 0, 10) {
		t.Fatalf("D1 advancement negative count must return checked error and fail closed, got (%v, %v)", ok, eerr)
	}

	// 3. AcceptPrecisionReduction & OfflinePrecisionReady equivalence corpus.
	for _, bps := range []int{0, 1999, 2000, 4500, 10000, 10001} {
		inRangeBPS := bps <= maxPolicyBasisPoints
		for _, rErr := range []int{0, 1} {
			for _, dErr := range []int{0, 1} {
				for _, wErr := range []int{0, 1} {
					wantOff := offlinePrecisionReadyRef(bps, rErr, dErr, wErr)
					gotOff := OfflinePrecisionReady(bps, rErr, dErr, wErr)
					evalOff, eerr := evalOfflinePrecisionReady(bps, rErr, dErr, wErr)
					directOff := voicepolicy.OfflinePrecisionReady(uint64(bps), uint64(rErr), uint64(dErr), uint64(wErr))
					fariOff, ferr := voicepolicy.TryOfflinePrecisionReady(uint64(bps), uint64(rErr), uint64(dErr), uint64(wErr))
					if ferr != nil || directOff != fariOff || fariOff.Ok != inRangeBPS {
						t.Fatalf("OfflinePrecisionReady range status mismatch (bps=%d): direct=%+v fari=%+v ferr=%v wantOK=%v", bps, directOff, fariOff, ferr, inRangeBPS)
					}
					if inRangeBPS && (eerr != nil || evalOff != wantOff || fariOff.Val != wantOff || gotOff != wantOff) {
						t.Fatalf("OfflinePrecisionReady in-range mismatch (bps=%d): go=%v eval=(%v,%v) fari=%+v want=%v", bps, gotOff, evalOff, eerr, fariOff, wantOff)
					}
					if !inRangeBPS && (eerr == nil || evalOff || gotOff || fariOff.Err.Tag != "BasisPointsOutOfRange") {
						t.Fatalf("OfflinePrecisionReady out-of-range mismatch (bps=%d): go=%v eval=(%v,%v) fari=%+v", bps, gotOff, evalOff, eerr, fariOff)
					}

					for _, listeners := range []int{0, 1, 2, 3, 4} {
						for _, losses := range []int{0, 2, 3} {
							for _, maxLoss := range []int{2, 3} {
								want := acceptPrecisionReductionRef(bps, rErr, dErr, wErr, listeners, losses, maxLoss)
								gotGo := AcceptPrecisionReduction(bps, rErr, dErr, wErr, listeners, losses, maxLoss)
								gotEval, perrEval := evalAcceptPrecisionReduction(bps, rErr, dErr, wErr, listeners, losses, maxLoss)
								gotDirect := voicepolicy.AcceptPrecisionReduction(
									uint64(bps), uint64(rErr), uint64(dErr), uint64(wErr),
									uint64(listeners), uint64(losses), uint64(maxLoss),
								)
								gotFari, perr := voicepolicy.TryAcceptPrecisionReduction(
									uint64(bps), uint64(rErr), uint64(dErr), uint64(wErr),
									uint64(listeners), uint64(losses), uint64(maxLoss),
								)
								if perr != nil || gotDirect != gotFari || gotFari.Ok != inRangeBPS {
									t.Fatalf("AcceptPrecisionReduction range status mismatch (bps=%d): direct=%+v fari=%+v perr=%v", bps, gotDirect, gotFari, perr)
								}
								if inRangeBPS && (perrEval != nil || gotEval != want || gotFari.Val != want || gotGo != want) {
									t.Fatalf("AcceptPrecisionReduction mismatch (bps=%d l=%d loss=%d max=%d): go=%v eval=(%v,%v) fari=%+v want=%v",
										bps, listeners, losses, maxLoss, gotGo, gotEval, perrEval, gotFari, want)
								}
								if !inRangeBPS && (perrEval == nil || gotEval || gotGo || gotFari.Err.Tag != "BasisPointsOutOfRange") {
									t.Fatalf("AcceptPrecisionReduction out-of-range mismatch (bps=%d): go=%v eval=(%v,%v) fari=%+v", bps, gotGo, gotEval, perrEval, gotFari)
								}
							}
						}
					}
				}
			}
		}
	}
	if ok, eerr := evalAcceptPrecisionReduction(-100, 0, 0, 0, 3, 0, 2); ok || eerr == nil || AcceptPrecisionReduction(-100, 0, 0, 0, 3, 0, 2) {
		t.Fatalf("negative BasisPoints must return checked error and fail closed, got (%v, %v)", ok, eerr)
	}

	// 4. HEAD-derived Fari 4 3-state (ok_true=1, ok_false=0, range_err=2) parity check.
	// Provenance header cryptographically binds HEAD commit 091f2fb source & generated hashes.
	h := sha256.New()
	fmt.Fprintf(h, "provenance:%s:%s:%s\n", headFari4VoiceCommit, headFari4VoiceSourceSHA, headFari4VoiceGenGoSHA256)
	rng := rand.New(rand.NewPCG(0x41646156, 0x44314432))
	var okTrue, okFalse, rangeErrs int
	recordTri := func(label string, pubBool, evalOK bool, evalErr error, directRes, tryRes voicepolicy.F5Result[bool, voicepolicy.RangeError], trapErr error) {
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
	for _, f0 := range []int{0, 5000, 15000, 15001, 40000, 1000000, 1000001} {
		for _, eng := range []int{0, 80, 150, 151, 10000, 10001} {
			for _, cost := range []int{0, 12, 50, 51, 60000, 60001} {
				for _, maxCost := range []int{40, 50, 51, 60001} {
					for _, clip := range []int{0, 1, 1000000001} {
						for _, we := range []int{0, 1, 1000000001} {
							evalOK, evalErr := evalAcceptProsodyJoin(f0, 15000, eng, 150, cost, maxCost, clip, we)
							fariDirect := voicepolicy.AcceptProsodyJoin(uint64(f0), 15000, uint64(eng), 150, uint64(cost), uint64(maxCost), uint64(clip), uint64(we))
							fariTry, ferr := voicepolicy.TryAcceptProsodyJoin(uint64(f0), 15000, uint64(eng), 150, uint64(cost), uint64(maxCost), uint64(clip), uint64(we))
							recordTri("prosody_grid", AcceptProsodyJoin(f0, 15000, eng, 150, cost, maxCost, clip, we), evalOK, evalErr, fariDirect, fariTry, ferr)
						}
					}
				}
			}
		}
	}
	pickMilliHz := func() int {
		switch rng.IntN(4) {
		case 0:
			return rng.IntN(16000)
		case 1:
			return 1000000 + rng.IntN(3)
		default:
			return rng.IntN(1200000)
		}
	}
	pickBPS := func() int {
		switch rng.IntN(4) {
		case 0:
			return 1998 + rng.IntN(5)
		case 1:
			return 9999 + rng.IntN(4)
		default:
			return rng.IntN(12000)
		}
	}
	pickCount := func() int {
		switch rng.IntN(5) {
		case 0:
			return 0
		case 1:
			return rng.IntN(30)
		case 2:
			return 999999999 + rng.IntN(4)
		default:
			return rng.IntN(5)
		}
	}
	pickMillis := func() int {
		switch rng.IntN(4) {
		case 0:
			return 38 + rng.IntN(16)
		case 1:
			return 59999 + rng.IntN(4)
		default:
			return rng.IntN(65000)
		}
	}
	for i := 0; i < 1000; i++ {
		a0, a1, a2, a3, a4, a5, a6, a7 := pickMilliHz(), pickMilliHz(), pickBPS(), pickBPS(), pickMillis(), pickMillis(), pickCount(), pickCount()
		evalA, errEvalA := evalAcceptProsodyJoin(a0, a1, a2, a3, a4, a5, a6, a7)
		tryA, errA := voicepolicy.TryAcceptProsodyJoin(uint64(a0), uint64(a1), uint64(a2), uint64(a3), uint64(a4), uint64(a5), uint64(a6), uint64(a7))
		recordTri("rand_prosody", AcceptProsodyJoin(a0, a1, a2, a3, a4, a5, a6, a7), evalA, errEvalA, voicepolicy.AcceptProsodyJoin(uint64(a0), uint64(a1), uint64(a2), uint64(a3), uint64(a4), uint64(a5), uint64(a6), uint64(a7)), tryA, errA)

		b0, b1, b2, b3, b4, b5 := pickCount(), pickCount(), pickCount(), pickCount(), pickCount(), pickMillis()
		evalB, errEvalB := evalAcceptD1Advancement(b0, b1, b2, b3, b4, b5)
		tryB, errB := voicepolicy.TryAcceptD1Advancement(uint64(b0), uint64(b1), uint64(b2), uint64(b3), uint64(b4), uint64(b5))
		recordTri("rand_d1_adv", AcceptD1Advancement(b0, b1, b2, b3, b4, b5), evalB, errEvalB, voicepolicy.AcceptD1Advancement(uint64(b0), uint64(b1), uint64(b2), uint64(b3), uint64(b4), uint64(b5)), tryB, errB)

		c0, c1, c2, c3 := pickBPS(), pickCount(), pickCount(), pickCount()
		evalC, errEvalC := evalOfflinePrecisionReady(c0, c1, c2, c3)
		tryC, errC := voicepolicy.TryOfflinePrecisionReady(uint64(c0), uint64(c1), uint64(c2), uint64(c3))
		recordTri("rand_d2_off", OfflinePrecisionReady(c0, c1, c2, c3), evalC, errEvalC, voicepolicy.OfflinePrecisionReady(uint64(c0), uint64(c1), uint64(c2), uint64(c3)), tryC, errC)

		d0, d1, d2, d3, d4, d5, d6 := pickBPS(), pickCount(), pickCount(), pickCount(), pickCount(), pickCount(), pickCount()
		evalD, errEvalD := evalAcceptPrecisionReduction(d0, d1, d2, d3, d4, d5, d6)
		tryD, errD := voicepolicy.TryAcceptPrecisionReduction(uint64(d0), uint64(d1), uint64(d2), uint64(d3), uint64(d4), uint64(d5), uint64(d6))
		recordTri("rand_d2_red", AcceptPrecisionReduction(d0, d1, d2, d3, d4, d5, d6), evalD, errEvalD, voicepolicy.AcceptPrecisionReduction(uint64(d0), uint64(d1), uint64(d2), uint64(d3), uint64(d4), uint64(d5), uint64(d6)), tryD, errD)
	}
	if okTrue != pinnedHeadVoiceOKTrue || okFalse != pinnedHeadVoiceOKFalse || rangeErrs != pinnedHeadVoiceRangeErr {
		t.Fatalf("HEAD Fari 4 vs Fari 5 voice 3-state counts mismatch: got=(okTrue=%d,okFalse=%d,rangeErr=%d) want=(%d,%d,%d)",
			okTrue, okFalse, rangeErrs, pinnedHeadVoiceOKTrue, pinnedHeadVoiceOKFalse, pinnedHeadVoiceRangeErr)
	}
	if gotHeadDigest := hex.EncodeToString(h.Sum(nil)); gotHeadDigest != pinnedHeadFari4VoiceTriSHA {
		t.Fatalf("HEAD Fari 4 vs Fari 5 voice 3-state reference corpus drift: got=%s want=%s", gotHeadDigest, pinnedHeadFari4VoiceTriSHA)
	}
}

func TestD1ProsodyContinuity(t *testing.T) {
	// Verify all 64 browser voice specialists (IDs 0..63) across 8 groups.
	specs := AllSpecialists()
	if len(specs) != TotalSpecialists || TotalSpecialists != 64 {
		t.Fatalf("expected 64 specialists, got %d", len(specs))
	}
	seenID := make(map[int]bool, 64)
	groupCounts := make(map[SpecialistGroup]int, 8)
	for _, sp := range specs {
		if sp.ID < 0 || sp.ID >= 64 {
			t.Fatalf("specialist ID out of range [0..63]: %d", sp.ID)
		}
		if seenID[sp.ID] {
			t.Fatalf("duplicate specialist ID %d", sp.ID)
		}
		seenID[sp.ID] = true
		groupCounts[sp.Group]++
	}
	if len(groupCounts) != 8 {
		t.Fatalf("expected 8 specialist groups, got %d", len(groupCounts))
	}
	for g, cnt := range groupCounts {
		if cnt != 8 {
			t.Fatalf("group %s has %d specialists, want 8", g, cnt)
		}
	}

	// Verify 24 utterances split 6/6/6/6 across categories.
	corpus := BuildD1Corpus(42)
	if len(corpus) != 24 {
		t.Fatalf("expected 24 D1 utterances, got %d", len(corpus))
	}
	catCounts := make(map[UtteranceCategory]int)
	for _, u := range corpus {
		catCounts[u.Category]++
	}
	for _, cat := range []UtteranceCategory{CategoryQuestion, CategoryCorrection, CategoryGentlePushback, CategoryExcitedSpeech} {
		if catCounts[cat] != 6 {
			t.Fatalf("category %s count = %d, want 6", cat, catCounts[cat])
		}
	}

	// Run D1 study and verify determinism across two runs.
	res, art, err := RunD1(42, "trackd-wave1")
	if err != nil {
		t.Fatalf("RunD1 failed: %v", err)
	}
	res2, _, err := RunD1(42, "trackd-wave1")
	if err != nil {
		t.Fatalf("RunD1 second run failed: %v", err)
	}
	if len(res.Utterances) != 72 {
		t.Fatalf("expected 72 utterance-mode rows (24x3), got %d", len(res.Utterances))
	}
	for i := range res.Utterances {
		if res.Utterances[i].WAVSHA256 != res2.Utterances[i].WAVSHA256 {
			t.Fatalf("non-deterministic WAV SHA-256 on %s/%s: %s vs %s",
				res.Utterances[i].ClipID, res.Utterances[i].Mode,
				res.Utterances[i].WAVSHA256, res2.Utterances[i].WAVSHA256)
		}
	}

	// Loudness matching (< 0.1 dB delta across all modes).
	if res.MaxCrossModeLoudnessDelta >= 0.1 {
		t.Fatalf("cross-mode loudness delta %.4f dB >= 0.1 dB", res.MaxCrossModeLoudnessDelta)
	}

	resetSum := res.ModeSummaries[ModeReset]
	persistSum := res.ModeSummaries[ModePersistent]
	lookSum := res.ModeSummaries[ModeLookahead]

	// Zero clipping and zero critical word errors across every mode.
	for _, s := range []D1ModeSummary{resetSum, persistSum, lookSum} {
		if s.TotalClippedSamples != 0 {
			t.Fatalf("mode %s had %d clipped samples (want 0)", s.Mode, s.TotalClippedSamples)
		}
		if s.TotalCriticalWordErrors != 0 {
			t.Fatalf("mode %s had %d critical word errors (want 0)", s.Mode, s.TotalCriticalWordErrors)
		}
		if s.MaxLoudnessDeltaDB >= 0.1 {
			t.Fatalf("mode %s loudness deviation %.4f dB >= 0.1 dB from target", s.Mode, s.MaxLoudnessDeltaDB)
		}
	}

	// Lookahead must reduce F0 jump and energy jump vs both reset and persistent.
	if !(lookSum.MedianF0JumpHz < persistSum.MedianF0JumpHz && persistSum.MedianF0JumpHz < resetSum.MedianF0JumpHz) {
		t.Fatalf("expected F0 jump ordering lookahead < persistent < reset; got %.2f, %.2f, %.2f Hz",
			lookSum.MedianF0JumpHz, persistSum.MedianF0JumpHz, resetSum.MedianF0JumpHz)
	}
	if !(lookSum.MedianEnergyJumpDB < persistSum.MedianEnergyJumpDB && persistSum.MedianEnergyJumpDB < resetSum.MedianEnergyJumpDB) {
		t.Fatalf("expected Energy jump ordering lookahead < persistent < reset; got %.2f, %.2f, %.2f dB",
			lookSum.MedianEnergyJumpDB, persistSum.MedianEnergyJumpDB, resetSum.MedianEnergyJumpDB)
	}

	// First-buffer overhead <= 50 ms.
	if res.LookaheadOverheadMS > float64(MaxFirstBufferCostMS) {
		t.Fatalf("lookahead first-buffer overhead %.2f ms exceeds %d ms limit", res.LookaheadOverheadMS, MaxFirstBufferCostMS)
	}
	if lookSum.FariJoinAcceptedCount != 24 {
		t.Fatalf("expected all 24 lookahead joins accepted by Fari guard, got %d/24", lookSum.FariJoinAcceptedCount)
	}

	// Verify join-to-specialist-group map accounts for all 64 specialists on lookahead joins.
	lookMapped := 0
	for _, jm := range res.JoinToSpecialistMap {
		if jm.Mode == ModeLookahead {
			lookMapped++
			if len(jm.ActiveGroupNames) != 8 || len(jm.ActiveSpecialists) != 64 {
				t.Fatalf("lookahead join %s mapped %d groups / %d specialists, want 8 / 64",
					jm.ClipID, len(jm.ActiveGroupNames), len(jm.ActiveSpecialists))
			}
		}
	}
	if lookMapped != 24 {
		t.Fatalf("expected 24 lookahead join specialist maps, got %d", lookMapped)
	}

	// Verify honest pending-listener decision.
	if !res.AcousticsImproved {
		t.Fatal("expected AcousticsImproved == true")
	}
	if res.ListenerScreen.Status != "pending" || res.ListenerScreen.CompletedListeners != 0 {
		t.Fatalf("expected pending listener screen (0/3), got %+v", res.ListenerScreen)
	}
	if res.FariAdvancementAccepted {
		t.Fatal("Fari D1 advancement gate must be false without 3 human listeners")
	}
	if res.Decision != replay.DecisionInconclusive {
		t.Fatalf("D1 decision = %q, want %q (listeners pending)", res.Decision, replay.DecisionInconclusive)
	}
	if len(res.BlindPairs) != 24 {
		t.Fatalf("expected 24 randomized blind pairs, got %d", len(res.BlindPairs))
	}

	// Verify redacted replay.ExperimentArtifact round-trip.
	outDir := filepath.Join(t.TempDir(), "D1", "run1")
	if err := replay.WriteArtifactDir(outDir, art); err != nil {
		t.Fatalf("WriteArtifactDir(D1) failed: %v", err)
	}
	loaded, err := replay.ReadArtifactDir(outDir)
	if err != nil {
		t.Fatalf("ReadArtifactDir(D1) failed: %v", err)
	}
	if len(loaded.Rows) != 72 || loaded.Summary.Decision != replay.DecisionInconclusive {
		t.Fatalf("unexpected reloaded D1 artifact: rows=%d decision=%q", len(loaded.Rows), loaded.Summary.Decision)
	}

	t.Logf("D1 summary: F0 jump median reset=%.2f Hz, persistent=%.2f Hz, lookahead=%.2f Hz (-%.1f%%); Energy jump median reset=%.2f dB, persistent=%.2f dB, lookahead=%.2f dB (-%.1f%%); loudness delta=%.4f dB; lookahead overhead=%.1f ms; decision=%s",
		resetSum.MedianF0JumpHz, persistSum.MedianF0JumpHz, lookSum.MedianF0JumpHz, res.F0JumpReductionPctVsCtrl,
		resetSum.MedianEnergyJumpDB, persistSum.MedianEnergyJumpDB, lookSum.MedianEnergyJumpDB, res.EngJumpReductionPctVsCtrl,
		res.MaxCrossModeLoudnessDelta, res.LookaheadOverheadMS, res.Decision)
}

func TestD2CodecRoundTripAndValidation(t *testing.T) {
	vectors := []ControlVector{
		{F0Hz: 185.25, F0Slope: 4.5, DurationMS: 92.4, EnergyDB: -1.8, SpectralTilt: -7.2, Breathiness: 0.14, VibratoDepth: 0.18, JoinBlend: 0.50},
		{F0Hz: 268.75, F0Slope: 18.2, DurationMS: 118.6, EnergyDB: 3.4, SpectralTilt: -5.1, Breathiness: 0.12, VibratoDepth: 0.28, JoinBlend: 0.90},
		{F0Hz: 60.0, F0Slope: -40.0, DurationMS: 20.0, EnergyDB: -36.0, SpectralTilt: -18.0, Breathiness: 0.0, VibratoDepth: 0.0, JoinBlend: 0.0},
		{F0Hz: 460.0, F0Slope: 40.0, DurationMS: 420.0, EnergyDB: 12.0, SpectralTilt: 6.0, Breathiness: 1.0, VibratoDepth: 1.5, JoinBlend: 1.0},
	}
	axes := AxisSpecs()

	// 1. Test MillionWordFallback header accounting and exact bounds.
	milProf := MillionWordFallback()
	if !milProf.UseMillionWord {
		t.Fatal("MillionWordFallback must set UseMillionWord = true")
	}
	milBytes, err := EncodeControls(vectors, milProf)
	if err != nil {
		t.Fatalf("EncodeControls(million) failed: %v", err)
	}
	wantMilLen := WireHeaderBytes + len(vectors)*million.Size
	if len(milBytes) != wantMilLen {
		t.Fatalf("million.Word serialized len = %d, want %d (8-byte header + %d*20)", len(milBytes), wantMilLen, len(vectors))
	}
	decMil, gotMilProf, err := DecodeControls(milBytes)
	if err != nil {
		t.Fatalf("DecodeControls(million) failed: %v", err)
	}
	if !gotMilProf.UseMillionWord || gotMilProf.Levels != milProf.Levels {
		t.Fatalf("decoded million profile mismatch: %+v", gotMilProf)
	}
	for i := range vectors {
		oa, da := vectors[i].ToArray(), decMil[i].ToArray()
		for ax := 0; ax < AxisCount; ax++ {
			maxStep := (axes[ax].Max - axes[ax].Min) / float64(Precision1000000-1)
			if diff := math.Abs(da[ax] - oa[ax]); diff > maxStep*0.5001 {
				t.Fatalf("million round-trip err phone[%d] axis %s: %.8f > %.8f", i, axes[ax].Name, diff, maxStep*0.5)
			}
		}
	}

	// 2. Test all 4 precision levels x 8 axes (one axis at a time) + MixedWidth.
	profiles := []PrecisionProfile{MixedWidthProfile()}
	for ax := 0; ax < AxisCount; ax++ {
		for _, lv := range SupportedPrecisionLevels() {
			p, perr := SingleAxisProfile(ax, lv)
			if perr != nil {
				t.Fatalf("SingleAxisProfile(%d, %d): %v", ax, lv, perr)
			}
			profiles = append(profiles, p)
		}
	}

	for _, prof := range profiles {
		enc, err := EncodeControls(vectors, prof)
		if err != nil {
			t.Fatalf("EncodeControls(%s): %v", prof.Name, err)
		}
		bitsPerPhone, err := prof.BitsPerPhone()
		if err != nil {
			t.Fatalf("BitsPerPhone(%s): %v", prof.Name, err)
		}
		wantLen := WireHeaderBytes + (len(vectors)*bitsPerPhone+7)/8
		if len(enc) != wantLen {
			t.Fatalf("profile %s serialized len = %d, want %d", prof.Name, len(enc), wantLen)
		}
		dec, gotProf, err := DecodeControls(enc)
		if err != nil {
			t.Fatalf("DecodeControls(%s): %v", prof.Name, err)
		}
		if gotProf.Levels != prof.Levels {
			t.Fatalf("profile %s decoded levels mismatch: got %v want %v", prof.Name, gotProf.Levels, prof.Levels)
		}
		for i := range vectors {
			oa, da := vectors[i].ToArray(), dec[i].ToArray()
			for ax := 0; ax < AxisCount; ax++ {
				maxHalfStep := 0.5 * (axes[ax].Max - axes[ax].Min) / float64(prof.Levels[ax]-1)
				if diff := math.Abs(da[ax] - oa[ax]); diff > maxHalfStep+1e-9 {
					t.Fatalf("profile %s phone[%d] axis %s err %.6f > half-step %.6f",
						prof.Name, i, axes[ax].Name, diff, maxHalfStep)
				}
			}
		}
	}

	// 3. Strict range & malformed wire rejection checks.
	badVec := vectors[0]
	badVec.F0Hz = 59.9
	if _, err := EncodeControls([]ControlVector{badVec}, MixedWidthProfile()); !errors.Is(err, ErrControlRange) {
		t.Fatalf("expected ErrControlRange for F0Hz below min, got %v", err)
	}
	badVec.F0Hz = math.NaN()
	if _, err := EncodeControls([]ControlVector{badVec}, milProf); !errors.Is(err, ErrControlRange) {
		t.Fatalf("expected ErrControlRange for NaN F0Hz, got %v", err)
	}

	// Corrupt header / payload / padding / out-of-range quantized code.
	mixEnc, err := EncodeControls(vectors[:1], MixedWidthProfile())
	if err != nil {
		t.Fatalf("EncodeControls(mixed 1 phone): %v", err)
	}
	// Truncated header.
	if _, _, err := DecodeControls(mixEnc[:4]); !errors.Is(err, ErrDecodeMalformed) {
		t.Fatalf("expected ErrDecodeMalformed on truncated header, got %v", err)
	}
	// Bad magic.
	badMagic := append([]byte(nil), mixEnc...)
	badMagic[0] = 0x00
	if _, _, err := DecodeControls(badMagic); !errors.Is(err, ErrDecodeMalformed) {
		t.Fatalf("expected ErrDecodeMalformed on bad magic, got %v", err)
	}
	// Non-zero trailing padding bits (86 bits -> 2 trailing pad bits in last byte).
	badPad := append([]byte(nil), mixEnc...)
	badPad[len(badPad)-1] |= 0x01
	if _, _, err := DecodeControls(badPad); !errors.Is(err, ErrDecodeMalformed) {
		t.Fatalf("expected ErrDecodeMalformed on non-zero padding bits, got %v", err)
	}
	// Out-of-range quantized symbol in 10-bit field (1023 >= 1000 on axis 1 F0Slope).
	badSym := make([]byte, len(mixEnc))
	copy(badSym, mixEnc[:WireHeaderBytes])
	// Axis 0 is 17 bits (0..16), axis 1 is 10 bits (17..26); write 1023 (0x3FF) into bits 17..26.
	writeBitsMSB(badSym[WireHeaderBytes:], 17, 10, 1023)
	if _, _, err := DecodeControls(badSym); !errors.Is(err, ErrControlRange) {
		t.Fatalf("expected ErrControlRange on decoded code 1023 >= 1000, got %v", err)
	}
	// Unsupported scale version.
	badScale := append([]byte(nil), mixEnc...)
	binary.BigEndian.PutUint16(badScale[4:6], 99)
	if _, _, err := DecodeControls(badScale); !errors.Is(err, ErrDecodeMalformed) {
		t.Fatalf("expected ErrDecodeMalformed on unsupported scale version, got %v", err)
	}
}

func TestD2PrecisionStudy(t *testing.T) {
	res, art, err := RunD2(42, "trackd-wave2")
	if err != nil {
		t.Fatalf("RunD2 failed: %v", err)
	}
	res2, _, err := RunD2(42, "trackd-wave2")
	if err != nil {
		t.Fatalf("RunD2 second run failed: %v", err)
	}

	if res.PhraseCount != 24 {
		t.Fatalf("expected 24 phrases, got %d", res.PhraseCount)
	}
	if len(res.OneAxisSweep) != 32 {
		t.Fatalf("expected 32 one-axis sweep entries (8x4), got %d", len(res.OneAxisSweep))
	}

	// Verify monotonic MAE reduction as precision rises 64 -> 1000 -> 100000 -> 1000000 per axis.
	for ax := 0; ax < AxisCount; ax++ {
		base := ax * 4
		for step := 0; step < 3; step++ {
			cur := res.OneAxisSweep[base+step]
			next := res.OneAxisSweep[base+step+1]
			if cur.RangeErrors != 0 || cur.DecodeErrors != 0 || cur.WordErrors != 0 {
				t.Fatalf("axis %s precision %d had errors: range=%d decode=%d word=%d",
					cur.AxisName, cur.Precision, cur.RangeErrors, cur.DecodeErrors, cur.WordErrors)
			}
			if next.MaxError > cur.MaxError+1e-12 {
				t.Fatalf("axis %s max error increased from %d (%.6f) to %d (%.6f)",
					cur.AxisName, cur.Precision, cur.MaxError, next.Precision, next.MaxError)
			}
		}
	}

	// Verify exact header accounting on baseline and mixed-width summaries.
	wantBaseBytes := res.PhraseCount*WireHeaderBytes + res.TotalPhones*million.Size
	if res.BaselineSummary.SerializedBytes != wantBaseBytes {
		t.Fatalf("baseline serialized bytes = %d, want %d", res.BaselineSummary.SerializedBytes, wantBaseBytes)
	}
	if res.MixedWidthSummary.ByteSavingsPct < 20.0 || res.MixedWidthSummary.ByteSavingsBPS < MinD2ByteSavingsBPS {
		t.Fatalf("mixed-width byte savings %.2f%% (%d bps) < 20%% gate",
			res.MixedWidthSummary.ByteSavingsPct, res.MixedWidthSummary.ByteSavingsBPS)
	}
	if res.MixedWidthSummary.RangeErrors != 0 || res.MixedWidthSummary.DecodeErrors != 0 || res.MixedWidthSummary.WordErrors != 0 {
		t.Fatalf("mixed-width had non-zero errors: %+v", res.MixedWidthSummary)
	}

	// Verify reference vector stability and VoiceBuildHash stability.
	if len(res.ReferenceVectors) < 5 {
		t.Fatalf("expected >= 5 reference vectors, got %d", len(res.ReferenceVectors))
	}
	if res.ReferenceDigestSHA256 != res2.ReferenceDigestSHA256 {
		t.Fatalf("reference vector digest not deterministic: %s vs %s", res.ReferenceDigestSHA256, res2.ReferenceDigestSHA256)
	}
	if res.VoiceBuildHash != VoiceBuildHash() || res.VoiceBuildHash == "" {
		t.Fatalf("VoiceBuildHash unstable: %q vs %q", res.VoiceBuildHash, VoiceBuildHash())
	}

	// Verify fallback is versioned million.Word.
	if !res.FallbackProfile.UseMillionWord || res.FallbackProfile.Levels != MillionWordFallback().Levels {
		t.Fatalf("fallback profile must be versioned million.Word, got %+v", res.FallbackProfile)
	}

	// Verify honest pending-listener decision.
	if !res.OfflineReady {
		t.Fatal("expected OfflineReady == true")
	}
	if res.FariReductionAccepted {
		t.Fatal("Fari D2 precision reduction gate must be false without 3 human listeners")
	}
	if res.ListenerScreen.Status != "pending" || res.ListenerScreen.CompletedListeners != 0 {
		t.Fatalf("expected pending listener screen (0/3), got %+v", res.ListenerScreen)
	}
	if res.Decision != replay.DecisionInconclusive {
		t.Fatalf("D2 decision = %q, want %q (3-listener blind screen pending)", res.Decision, replay.DecisionInconclusive)
	}

	// Verify redacted replay.ExperimentArtifact round-trip.
	outDir := filepath.Join(t.TempDir(), "D2", "run1")
	if err := replay.WriteArtifactDir(outDir, art); err != nil {
		t.Fatalf("WriteArtifactDir(D2) failed: %v", err)
	}
	loaded, err := replay.ReadArtifactDir(outDir)
	if err != nil {
		t.Fatalf("ReadArtifactDir(D2) failed: %v", err)
	}
	if len(loaded.Rows) != 48 || loaded.Summary.Decision != replay.DecisionInconclusive {
		t.Fatalf("unexpected reloaded D2 artifact: rows=%d decision=%q", len(loaded.Rows), loaded.Summary.Decision)
	}

	t.Logf("D2 summary: phrases=%d phones=%d; baseline=%d B (headers incl.), mixed_width=%d B (-%.2f%%, %d bps); enc=%.1f ns/ph dec=%.1f ns/ph; acoustic SNR=%.1f dB; refDigest=%s; decision=%s",
		res.PhraseCount, res.TotalPhones,
		res.BaselineSummary.SerializedBytes, res.MixedWidthSummary.SerializedBytes,
		res.MixedWidthSummary.ByteSavingsPct, res.MixedWidthSummary.ByteSavingsBPS,
		res.MixedWidthSummary.EncodeNSPerPhone, res.MixedWidthSummary.DecodeNSPerPhone,
		res.MixedWidthSummary.MeanAcousticSNRDB, res.ReferenceDigestSHA256[:16], res.Decision)
}
