package registry_test

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/groundeddocs"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/registry"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

func TestRegistryHardeningB3B6B7(t *testing.T) {
	cat, rep, err := registry.NewQ0()
	if err != nil {
		t.Fatalf("NewQ0: %v", err)
	}
	packs := cat.Registry.AllPacks()
	if len(packs) != registry.ExpectedQ0Roots {
		t.Fatalf("expected %d Q0 packs, got %d", registry.ExpectedQ0Roots, len(packs))
	}
	if rep.ControlRunCount != 757 {
		t.Fatalf("expected 757 Q0 controls, got %d", rep.ControlRunCount)
	}

	totalControls := 0
	fariPackCount := 0
	fariReadCount := 0
	uxBasicRespPerfCount := 0
	uxAdvRespPerfCount := 0

	for _, p := range packs {
		// B6: every base packet has >= 1 PublicExample and non-empty Constraints.
		if len(p.Packet.PublicExamples) < 1 {
			t.Errorf("%s: base packet missing PublicExamples", p.Case.ID)
		}
		if len(p.Packet.Constraints) == 0 {
			t.Errorf("%s: base packet missing Constraints", p.Case.ID)
		}
		if strings.Contains(p.Packet.Prompt, "responsive_perf") && !strings.Contains(p.Packet.Prompt, "responsive_performance") {
			t.Errorf("%s: base packet prompt still references responsive_perf", p.Case.ID)
		}

		isFari := p.Case.Domain == wire.DomainFariRead || p.Case.Domain == wire.DomainFariWrite
		isFariRead := p.Case.Domain == wire.DomainFariRead
		if isFari {
			fariPackCount++
			if p.Packet.Assets == nil || len(p.Packet.Assets) != 0 {
				t.Errorf("%s: cold base Packet.Assets must be non-nil empty, got %#v", p.Case.ID, p.Packet.Assets)
			}
			if len(p.AssetManifest) == 0 {
				t.Errorf("%s: Fari pack missing AssetManifest", p.Case.ID)
			}
			seenManifest := make(map[string]wire.AssetRef, len(p.AssetManifest))
			for _, ref := range p.AssetManifest {
				if _, dup := seenManifest[ref.ID]; dup {
					t.Errorf("%s: duplicate AssetManifest entry %q", p.Case.ID, ref.ID)
				}
				wantRef, ok := groundeddocs.AssetRef(ref.ID)
				if !ok {
					t.Errorf("%s: non-groundeddocs AssetManifest entry %q", p.Case.ID, ref.ID)
					continue
				}
				if ref != wantRef {
					t.Errorf("%s: AssetManifest %q = %+v, want %+v", p.Case.ID, ref.ID, ref, wantRef)
				}
				seenManifest[ref.ID] = ref
			}
		}
		if isFariRead {
			fariReadCount++
			assertFariReadPrompt(t, p.Case.ID, "base", p.Packet.Prompt)
		}

		grader, ok := cat.Registry.GraderFor(p.Case.ID)
		if !ok {
			t.Fatalf("missing grader for %s", p.Case.ID)
		}

		var groundedVariantSHA string
		var groundedVariantItemKey string
		var groundedVariantJSON string
		coldSiblingKeys := make(map[string]struct{})
		coldSiblingSHAs := make(map[string]struct{})

		for _, c := range p.Controls {
			totalControls++
			if c.SiblingPacket != nil {
				if len(c.SiblingPacket.PublicExamples) < 1 {
					t.Errorf("%s/%s: sibling/variant packet missing PublicExamples", p.Case.ID, c.ControlID)
				}
				if len(c.SiblingPacket.Constraints) == 0 {
					t.Errorf("%s/%s: sibling/variant packet missing Constraints", p.Case.ID, c.ControlID)
				}
				if isFariRead {
					assertFariReadPrompt(t, p.Case.ID, c.ControlID, c.SiblingPacket.Prompt)
				}
			}

			if isFari {
				if c.ControlKind != wire.ControlSibling && c.Condition == wire.ConditionGrounded {
					if c.SiblingPacket == nil {
						t.Errorf("%s/%s: grounded control missing SiblingPacket", p.Case.ID, c.ControlID)
					} else {
						if len(c.SiblingPacket.Assets) == 0 {
							t.Errorf("%s/%s: grounded variant packet missing Assets", p.Case.ID, c.ControlID)
						}
						for _, ref := range c.SiblingPacket.Assets {
							wantRef, ok := groundeddocs.AssetRef(ref.ID)
							if !ok || ref != wantRef {
								t.Errorf("%s/%s: invalid groundeddocs asset %+v", p.Case.ID, c.ControlID, ref)
							}
						}
						if c.PacketSHA == p.Case.PacketSHA {
							t.Errorf("%s/%s: grounded PacketSHA equals cold base PacketSHA", p.Case.ID, c.ControlID)
						}
						if c.SiblingPacket.ItemKey == p.Packet.ItemKey {
							t.Errorf("%s/%s: grounded ItemKey equals cold base ItemKey", p.Case.ID, c.ControlID)
						}
						raw, err := wire.CanonicalMarshal(*c.SiblingPacket)
						if err != nil {
							t.Fatalf("%s/%s: CanonicalMarshal grounded variant: %v", p.Case.ID, c.ControlID, err)
						}
						if groundedVariantSHA == "" {
							groundedVariantSHA = c.PacketSHA
							groundedVariantItemKey = c.SiblingPacket.ItemKey
							groundedVariantJSON = string(raw)
						} else if c.PacketSHA != groundedVariantSHA || c.SiblingPacket.ItemKey != groundedVariantItemKey || string(raw) != groundedVariantJSON {
							t.Errorf("%s/%s: grounded condition control did not share identical grounded variant SiblingPacket", p.Case.ID, c.ControlID)
						}
					}
				}
				if c.ControlKind == wire.ControlSibling && c.SiblingPacket != nil {
					if c.Condition == wire.ConditionCold {
						if c.SiblingPacket.Assets == nil || len(c.SiblingPacket.Assets) != 0 {
							t.Errorf("%s/%s: cold sibling Assets must be non-nil empty, got %#v", p.Case.ID, c.ControlID, c.SiblingPacket.Assets)
						}
						coldSiblingKeys[c.SiblingPacket.ItemKey] = struct{}{}
						coldSiblingSHAs[c.PacketSHA] = struct{}{}
					} else if c.Condition == wire.ConditionGrounded {
						if len(c.SiblingPacket.Assets) == 0 {
							t.Errorf("%s/%s: grounded sibling packet missing Assets", p.Case.ID, c.ControlID)
						}
						for _, ref := range c.SiblingPacket.Assets {
							wantRef, ok := groundeddocs.AssetRef(ref.ID)
							if !ok || ref != wantRef {
								t.Errorf("%s/%s: grounded sibling invalid asset %+v", p.Case.ID, c.ControlID, ref)
							}
						}
						if c.SiblingPacket.ItemKey == p.Packet.ItemKey || c.PacketSHA == p.Case.PacketSHA {
							t.Errorf("%s/%s: grounded sibling reused base ItemKey/PacketSHA", p.Case.ID, c.ControlID)
						}
						if _, dup := coldSiblingKeys[c.SiblingPacket.ItemKey]; dup {
							t.Errorf("%s/%s: grounded sibling reused cold sibling ItemKey %q", p.Case.ID, c.ControlID, c.SiblingPacket.ItemKey)
						}
						if _, dup := coldSiblingSHAs[c.PacketSHA]; dup {
							t.Errorf("%s/%s: grounded sibling reused cold sibling PacketSHA %s", p.Case.ID, c.ControlID, c.PacketSHA)
						}
						if c.SiblingPacket.ItemKey == groundedVariantItemKey || c.PacketSHA == groundedVariantSHA {
							t.Errorf("%s/%s: grounded sibling reused shared grounded variant ItemKey/PacketSHA", p.Case.ID, c.ControlID)
						}
					}
				}
			}

			// B7: RefutedClaims > 0 never emits AdjudicationAuto; HardFailIDs > 0 always forces 0/false.
			pkt := p.Packet
			if c.SiblingPacket != nil {
				pkt = *c.SiblingPacket
			}
			g, err := grader.Grade(wire.GradeInput{
				Packet:     pkt,
				Oracle:     p.Oracle,
				Submission: c.Submission,
				Proofs:     slices.Clone(c.Proofs),
			})
			if err != nil {
				t.Fatalf("%s/%s: Grade failed: %v", p.Case.ID, c.ControlID, err)
			}
			if g.RefutedClaims > 0 && g.Adjudication == wire.AdjudicationAuto {
				t.Errorf("%s/%s: RefutedClaims=%d emitted AdjudicationAuto instead of hold", p.Case.ID, c.ControlID, g.RefutedClaims)
			}
			if g.RefutedClaims > 0 && g.Adjudication != wire.AdjudicationHold {
				t.Errorf("%s/%s: RefutedClaims=%d emitted Adjudication=%q, want hold", p.Case.ID, c.ControlID, g.RefutedClaims, g.Adjudication)
			}
			if len(g.HardFailIDs) > 0 {
				if g.ScoreBP == nil || *g.ScoreBP != 0 || g.Passed == nil || *g.Passed {
					t.Errorf("%s/%s: HardFailIDs=%v did not force score=0/passed=false (score=%v passed=%v)",
						p.Case.ID, c.ControlID, g.HardFailIDs, g.ScoreBP, g.Passed)
				}
			}

			rawGrade, err := wire.CanonicalMarshal(g)
			if err != nil {
				t.Fatalf("%s/%s: CanonicalMarshal(Grade): %v", p.Case.ID, c.ControlID, err)
			}
			if strings.Contains(string(rawGrade), `"responsive_perf"`) {
				t.Errorf("%s/%s: grade still contains deprecated responsive_perf axis", p.Case.ID, c.ControlID)
			}
			if p.Case.Domain == wire.DomainUX {
				if _, ok := g.AxesBP["responsive_performance"]; ok {
					if p.Case.ID <= "u05" {
						uxBasicRespPerfCount++
					} else {
						uxAdvRespPerfCount++
					}
				}
			}
		}

		rawPack, err := wire.CanonicalMarshal(p)
		if err != nil {
			t.Fatalf("%s: CanonicalMarshal(Pack): %v", p.Case.ID, err)
		}
		if strings.Contains(string(rawPack), `"responsive_perf"`) {
			t.Errorf("%s: pack still contains deprecated responsive_perf axis", p.Case.ID)
		}
	}

	if totalControls != 757 {
		t.Fatalf("expected 757 controls checked, got %d", totalControls)
	}
	if fariPackCount != 20 || fariReadCount != 10 {
		t.Fatalf("expected 20 Fari packs (10 fari_read), got %d (%d)", fariPackCount, fariReadCount)
	}
	if uxBasicRespPerfCount == 0 || uxAdvRespPerfCount == 0 {
		t.Fatalf("expected responsive_performance axis in both ux/basic (%d) and ux/advanced (%d)", uxBasicRespPerfCount, uxAdvRespPerfCount)
	}
}

func assertFariReadPrompt(t *testing.T, caseID, scope, promptJSON string) {
	t.Helper()
	var fields struct {
		FariSource string `json:"fari_source"`
		GoSource   string `json:"go_source"`
	}
	if err := json.Unmarshal([]byte(promptJSON), &fields); err != nil {
		t.Fatalf("%s/%s: unmarshal fari_read prompt: %v", caseID, scope, err)
	}
	if strings.TrimSpace(fields.FariSource) == "" {
		t.Errorf("%s/%s: missing fari_source in fari_read prompt", caseID, scope)
		return
	}
	if !strings.HasPrefix(fields.FariSource, "fari 2\n") &&
		!strings.HasPrefix(fields.FariSource, "fari 4\n") &&
		!strings.HasPrefix(fields.FariSource, "fari 5\n") {
		t.Errorf("%s/%s: fari_source does not start with fari 2/4/5 header: %q", caseID, scope, fields.FariSource)
	}
	if (caseID == "r05" || caseID == "r07") && strings.TrimSpace(fields.GoSource) == "" {
		t.Errorf("%s/%s: missing go_source for %s", caseID, scope, caseID)
	}
}
