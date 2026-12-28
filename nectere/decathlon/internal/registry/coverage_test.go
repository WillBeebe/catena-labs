package registry_test

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"

	readbasic "github.com/WillBeebe/catena-labs/nectere/decathlon/domains/fari_read/basic"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/fixture"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/groundeddocs"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/registry"
	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

func attachSharedGroundedPacket(t *testing.T, p *wire.Pack, itemKey string, docID string) (wire.Packet, string) {
	t.Helper()
	ref := groundeddocs.MustAssetRef(docID)
	p.AssetManifest = []wire.AssetRef{ref}
	gPkt := p.Packet
	gPkt.ItemKey = itemKey
	gPkt.Assets = []wire.AssetRef{ref}
	gPkt.Constraints = slices.Clone(p.Packet.Constraints)
	gPkt.PublicExamples = slices.Clone(p.Packet.PublicExamples)
	gSHA, err := wire.CanonicalSHA256(gPkt)
	if err != nil {
		t.Fatalf("canonical grounded packet: %v", err)
	}
	attached := 0
	for i := range p.Controls {
		c := &p.Controls[i]
		if c.ControlKind != wire.ControlSibling && c.Condition == wire.ConditionGrounded {
			cp := gPkt
			c.SiblingPacket = &cp
			c.PacketSHA = gSHA
			attached++
		}
	}
	if attached < 2 {
		t.Fatalf("case %q had only %d non-sibling grounded controls; need >= 2", p.Case.ID, attached)
	}
	return gPkt, gSHA
}

func TestVerifyCoverageGroundedItemKeys(t *testing.T) {
	cases := readbasic.Cases()
	if len(cases) < 2 {
		t.Fatalf("expected >= 2 fari_read/basic packs, got %d", len(cases))
	}

	makeReg := func(t *testing.T, packs ...wire.Pack) *wire.Registry {
		t.Helper()
		reg := wire.NewRegistry()
		if err := reg.Register(packs, noopDomain{id: wire.DomainFariRead}); err != nil {
			t.Fatalf("Register: %v", err)
		}
		return reg
	}

	t.Run("AllowsSharedItemKeyAcrossSamePackGroundedControls", func(t *testing.T) {
		p1 := clonePack(t, cases[0])
		p2 := clonePack(t, cases[1])
		attachSharedGroundedPacket(t, &p1, "item_grounded_shared_0001", groundeddocs.DocFari2ID)
		attachSharedGroundedPacket(t, &p2, "item_grounded_shared_0002", groundeddocs.DocFari5ID)

		reg := makeReg(t, p1, p2)
		opts := registry.CoverageOptions{
			ExpectedRoots:            2,
			ExpectedCaseConditions:   4,
			MinControlsPerCondition:  3,
			RequireUniqueControlIDs:  true,
			RequireCoreControlKinds:  true,
			ExpectedDomainConditions: map[string][]string{wire.DomainFariRead: {wire.ConditionCold, wire.ConditionGrounded}},
		}
		rep, err := registry.VerifyCoverage(reg, opts)
		if err != nil {
			t.Fatalf("VerifyCoverage failed on valid shared grounded packets: %v", err)
		}
		if rep.RootCount != 2 || rep.CaseConditionCount != 4 {
			t.Fatalf("unexpected report counts: roots=%d conds=%d", rep.RootCount, rep.CaseConditionCount)
		}

		// Concurrent VerifyCoverage calls remain race-free.
		var wg sync.WaitGroup
		for range 8 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if _, err := registry.VerifyCoverage(reg, opts); err != nil {
					t.Errorf("concurrent VerifyCoverage failed: %v", err)
				}
			}()
		}
		wg.Wait()
	})

	t.Run("RejectsCrossPackGroundedItemKeyReuse", func(t *testing.T) {
		p1 := clonePack(t, cases[0])
		p2 := clonePack(t, cases[1])
		gPkt1, gSHA1 := attachSharedGroundedPacket(t, &p1, "item_grounded_cross_0001", groundeddocs.DocFari2ID)
		// Even with an identical PacketSHA and ItemKey, cross-pack reuse must fail.
		p2.AssetManifest = slices.Clone(p1.AssetManifest)
		for i := range p2.Controls {
			c := &p2.Controls[i]
			if c.ControlKind != wire.ControlSibling && c.Condition == wire.ConditionGrounded {
				cp := gPkt1
				c.SiblingPacket = &cp
				c.PacketSHA = gSHA1
			}
		}
		reg := makeReg(t, p1, p2)
		if _, err := registry.VerifyCoverage(reg, registry.CoverageOptions{}); !errors.Is(err, registry.ErrDuplicateBinding) {
			t.Fatalf("expected ErrDuplicateBinding for cross-pack grounded item_key reuse, got %v", err)
		}

		// Cross-pack base packet reusing pack1's grounded ItemKey.
		p3 := clonePack(t, cases[1])
		p3.Packet.ItemKey = gPkt1.ItemKey
		p3.Case.PacketSHA, _ = wire.CanonicalSHA256(p3.Packet)
		for i := range p3.Controls {
			if p3.Controls[i].SiblingPacket == nil {
				p3.Controls[i].PacketSHA = p3.Case.PacketSHA
			}
		}
		regBase := makeReg(t, p1, p3)
		if _, err := registry.VerifyCoverage(regBase, registry.CoverageOptions{}); !errors.Is(err, registry.ErrDuplicateBinding) {
			t.Fatalf("expected ErrDuplicateBinding for cross-pack base reusing grounded item_key, got %v", err)
		}
	})

	t.Run("RejectsDistinctPacketSHASharingItemKey", func(t *testing.T) {
		p := clonePack(t, cases[0])
		attachSharedGroundedPacket(t, &p, "item_grounded_diffsha_0001", groundeddocs.DocFari2ID)
		seen := 0
		for i := range p.Controls {
			c := &p.Controls[i]
			if c.ControlKind != wire.ControlSibling && c.Condition == wire.ConditionGrounded {
				seen++
				if seen == 2 {
					cp := *c.SiblingPacket
					cp.Prompt += " "
					sha, err := wire.CanonicalSHA256(cp)
					if err != nil {
						t.Fatal(err)
					}
					c.SiblingPacket = &cp
					c.PacketSHA = sha
					break
				}
			}
		}
		reg := makeReg(t, p)
		if _, err := registry.VerifyCoverage(reg, registry.CoverageOptions{}); !errors.Is(err, registry.ErrDuplicateBinding) {
			t.Fatalf("expected ErrDuplicateBinding for distinct PacketSHA sharing item_key, got %v", err)
		}
	})

	t.Run("RejectsControlSiblingReuseBothOrders", func(t *testing.T) {
		for _, reverse := range []bool{false, true} {
			for _, sameSHA := range []bool{false, true} {
				p := clonePack(t, cases[0])
				gPkt, gSHA := attachSharedGroundedPacket(t, &p, "item_grounded_sibcol_0001", groundeddocs.DocFari2ID)
				for i := range p.Controls {
					c := &p.Controls[i]
					if c.ControlKind == wire.ControlSibling && c.Condition == wire.ConditionGrounded {
						if sameSHA {
							cp := gPkt
							c.SiblingPacket = &cp
							c.PacketSHA = gSHA
						} else {
							cp := *c.SiblingPacket
							cp.ItemKey = gPkt.ItemKey
							sha, err := wire.CanonicalSHA256(cp)
							if err != nil {
								t.Fatal(err)
							}
							c.SiblingPacket = &cp
							c.PacketSHA = sha
						}
						break
					}
				}
				if reverse {
					slices.Reverse(p.Controls)
				}
				reg := makeReg(t, p)
				if _, err := registry.VerifyCoverage(reg, registry.CoverageOptions{}); !errors.Is(err, registry.ErrDuplicateBinding) {
					t.Fatalf("reverse=%v sameSHA=%v: expected ErrDuplicateBinding for ControlSibling reuse, got %v", reverse, sameSHA, err)
				}
			}
		}
	})

	t.Run("RejectsBaseItemKeyAndColdSharingAndTwoSiblings", func(t *testing.T) {
		// 1. Grounded non-sibling control reusing base packet ItemKey.
		p1 := clonePack(t, cases[0])
		attachSharedGroundedPacket(t, &p1, p1.Packet.ItemKey, groundeddocs.DocFari2ID)
		if _, err := registry.VerifyCoverage(makeReg(t, p1), registry.CoverageOptions{}); !errors.Is(err, registry.ErrDuplicateBinding) {
			t.Fatalf("expected ErrDuplicateBinding for grounded reusing base item_key, got %v", err)
		}

		// 2. Two non-sibling ConditionCold controls sharing identical SiblingPacket/ItemKey.
		p2 := clonePack(t, cases[0])
		coldPkt := p2.Packet
		coldPkt.ItemKey = "item_cold_shared_0001"
		coldPkt.Constraints = slices.Clone(p2.Packet.Constraints)
		coldPkt.PublicExamples = slices.Clone(p2.Packet.PublicExamples)
		coldPkt.Assets = slices.Clone(p2.Packet.Assets)
		coldSHA, err := wire.CanonicalSHA256(coldPkt)
		if err != nil {
			t.Fatal(err)
		}
		for i := range p2.Controls {
			c := &p2.Controls[i]
			if c.ControlKind != wire.ControlSibling && c.Condition == wire.ConditionCold {
				cp := coldPkt
				c.SiblingPacket = &cp
				c.PacketSHA = coldSHA
			}
		}
		if _, err := registry.VerifyCoverage(makeReg(t, p2), registry.CoverageOptions{}); !errors.Is(err, registry.ErrDuplicateBinding) {
			t.Fatalf("expected ErrDuplicateBinding for cold controls sharing sibling item_key, got %v", err)
		}

		// 3. Two ControlSibling controls sharing identical SiblingPacket/ItemKey.
		p3 := clonePack(t, cases[0])
		var firstSib *wire.ControlFixture
		for i := range p3.Controls {
			if p3.Controls[i].ControlKind == wire.ControlSibling {
				if firstSib == nil {
					firstSib = &p3.Controls[i]
				} else {
					cp := *firstSib.SiblingPacket
					p3.Controls[i].SiblingPacket = &cp
					p3.Controls[i].PacketSHA = firstSib.PacketSHA
					break
				}
			}
		}
		if _, err := registry.VerifyCoverage(makeReg(t, p3), registry.CoverageOptions{}); !errors.Is(err, registry.ErrDuplicateBinding) {
			t.Fatalf("expected ErrDuplicateBinding for two ControlSiblings sharing item_key, got %v", err)
		}

		// 4. Cross-pack ControlSibling reusing another pack's grounded ItemKey.
		p4 := clonePack(t, cases[0])
		p5 := clonePack(t, cases[1])
		gPkt4, _ := attachSharedGroundedPacket(t, &p4, "item_grounded_cross_sib_0001", groundeddocs.DocFari2ID)
		for i := range p5.Controls {
			if p5.Controls[i].ControlKind == wire.ControlSibling {
				cp := *p5.Controls[i].SiblingPacket
				cp.ItemKey = gPkt4.ItemKey
				p5.Controls[i].SiblingPacket = &cp
				p5.Controls[i].PacketSHA, _ = wire.CanonicalSHA256(cp)
				break
			}
		}
		if _, err := registry.VerifyCoverage(makeReg(t, p4, p5), registry.CoverageOptions{}); !errors.Is(err, registry.ErrDuplicateBinding) {
			t.Fatalf("expected ErrDuplicateBinding for cross-pack ControlSibling reusing grounded item_key, got %v", err)
		}
	})

	t.Run("AllEmbeddedDocsPassFixtureLeakCheckAcrossQ0FariPacks", func(t *testing.T) {
		allRefs := groundeddocs.AllRefs()
		allAssets := groundeddocs.Assets()
		reg := wire.NewRegistry()
		splitReg := make(map[string]string, 20)
		var rawFariPacks []wire.Pack
		var fariPacks []wire.Pack
		cat, _, err := registry.NewQ0()
		if err != nil {
			t.Fatalf("NewQ0: %v", err)
		}
		for i, orig := range cat.Registry.AllPacks() {
			if orig.Case.Domain != wire.DomainFariRead && orig.Case.Domain != wire.DomainFariWrite {
				continue
			}
			rawFariPacks = append(rawFariPacks, clonePack(t, orig))
			p := clonePack(t, orig)
			seenManifest := make(map[string]struct{}, len(p.AssetManifest))
			for _, ref := range p.AssetManifest {
				seenManifest[ref.ID] = struct{}{}
			}
			manifest := slices.Clone(p.AssetManifest)
			for _, ref := range allRefs {
				if _, exists := seenManifest[ref.ID]; !exists {
					seenManifest[ref.ID] = struct{}{}
					manifest = append(manifest, ref)
				}
			}
			p.AssetManifest = manifest
			gPkt := p.Packet
			gPkt.ItemKey = fmt.Sprintf("item_q0_grounded_check_%02d", i)
			gPkt.Assets = slices.Clone(allRefs)
			gPkt.Constraints = slices.Clone(p.Packet.Constraints)
			gPkt.PublicExamples = slices.Clone(p.Packet.PublicExamples)
			gSHA, err := wire.CanonicalSHA256(gPkt)
			if err != nil {
				t.Fatalf("%s canonical grounded packet: %v", p.Case.ID, err)
			}
			for ci := range p.Controls {
				c := &p.Controls[ci]
				if c.ControlKind != wire.ControlSibling && c.Condition == wire.ConditionGrounded {
					cp := gPkt
					c.SiblingPacket = &cp
					c.PacketSHA = gSHA
				}
			}
			if err := reg.Register([]wire.Pack{p}, noopDomain{id: p.Case.Domain}); err != nil {
				t.Fatalf("%s register: %v", p.Case.ID, err)
			}
			splitReg[p.Case.FamilyID] = p.Case.Split
			fariPacks = append(fariPacks, p)
		}
		if len(fariPacks) != 20 {
			t.Fatalf("expected 20 Q0 Fari packs, got %d", len(fariPacks))
		}
		if _, err := fixture.ValidatePacks(rawFariPacks, fixture.ValidateOptions{Assets: allAssets, SplitRegistry: splitReg, RequireAssetBlobs: true}); err != nil {
			t.Fatalf("ValidatePacks rejected built-in NewQ0 Fari packs: %v", err)
		}
		if _, err := fixture.ValidatePacks(fariPacks, fixture.ValidateOptions{Assets: allAssets, SplitRegistry: splitReg, RequireAssetBlobs: true}); err != nil {
			t.Fatalf("ValidatePacks rejected embedded groundeddocs on Q0 Fari packs: %v", err)
		}
		if _, err := registry.VerifyCoverage(reg, registry.CoverageOptions{ExpectedRoots: 20, ExpectedCaseConditions: 40, RequireUniqueControlIDs: true, RequireCoreControlKinds: true}); err != nil {
			t.Fatalf("VerifyCoverage rejected grounded Q0 Fari packs: %v", err)
		}
	})
}
