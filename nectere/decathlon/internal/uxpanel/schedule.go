package uxpanel

import (
	"cmp"
	"fmt"
	"math/big"
	"slices"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

// BuildBlindedSchedule deterministically constructs blinded primary and reversed
// A/B mirror presentations plus separate private BlindingKeys.
//
// It never mutates caller inputs, is strictly invariant to the order of pairs,
// enforces single-protocol and single-origin consistency, guarantees
// ceil(N * MirrorRateBP / 10000) reversed mirrors, swaps SideA/SideB mappings
// and captures identically on every mirror, and scans every generated
// BlindedPresentation for label/identity leakage before returning.
func BuildBlindedSchedule(pairs []PairSpec, cfg ScheduleConfig) (Schedule, error) {
	if err := cfg.Validate(); err != nil {
		return Schedule{}, err
	}
	if len(pairs) == 0 {
		return Schedule{}, fmt.Errorf("%w: pairs must be non-empty", ErrInvalidPair)
	}

	sorted := make([]PairSpec, len(pairs))
	seenPair := make(map[string]bool, len(pairs))
	var protocolSHA, origin string
	for i, p := range pairs {
		if err := p.Validate(); err != nil {
			return Schedule{}, fmt.Errorf("pairs[%d]: %w", i, err)
		}
		if seenPair[p.PairKey] {
			return Schedule{}, fmt.Errorf("%w: pair_key %s", ErrDuplicateID, p.PairKey)
		}
		seenPair[p.PairKey] = true
		if protocolSHA == "" {
			protocolSHA = p.ProtocolSHA
		} else if p.ProtocolSHA != protocolSHA {
			return Schedule{}, fmt.Errorf("%w: got %s want %s", ErrMixedProtocol, p.ProtocolSHA, protocolSHA)
		}
		if origin == "" {
			origin = p.Origin
		} else if p.Origin != origin {
			return Schedule{}, fmt.Errorf("%w: got %q want %q", ErrMixedOrigin, p.Origin, origin)
		}
		sorted[i] = p
	}
	slices.SortFunc(sorted, func(a, b PairSpec) int {
		return cmp.Compare(a.PairKey, b.PairKey)
	})

	mirrorTarget, err := ceilRatioBP(int64(len(sorted)), cfg.MirrorRateBP)
	if err != nil {
		return Schedule{}, err
	}

	type mirrorRank struct {
		pairKey string
		digest  string
	}
	ranks := make([]mirrorRank, len(sorted))
	for i, p := range sorted {
		d, err := wire.SeedDigest(cfg.Seed, "uxpanel/mirror-rank/v1/"+p.PairKey)
		if err != nil {
			return Schedule{}, err
		}
		ranks[i] = mirrorRank{pairKey: p.PairKey, digest: d}
	}
	slices.SortFunc(ranks, func(a, b mirrorRank) int {
		if c := cmp.Compare(a.digest, b.digest); c != 0 {
			return c
		}
		return cmp.Compare(a.pairKey, b.pairKey)
	})

	mirrorSet := make(map[string]bool, mirrorTarget)
	for i := int64(0); i < mirrorTarget; i++ {
		mirrorSet[ranks[i].pairKey] = true
	}

	presentations := make([]BlindedPresentation, 0, len(sorted)+int(mirrorTarget))
	keys := make([]BlindingKey, 0, len(sorted)+int(mirrorTarget))

	for _, p := range sorted {
		sideDigest, err := wire.SeedDigest(cfg.Seed, "uxpanel/side-order/v1/"+p.PairKey)
		if err != nil {
			return Schedule{}, err
		}
		treatFirst := (sideDigest[0] >= '0' && sideDigest[0] <= '7')

		primIDDigest, err := wire.SeedDigest(cfg.Seed, "uxpanel/pres-id/v1/0/"+p.PairKey)
		if err != nil {
			return Schedule{}, err
		}
		primID := "pres_" + primIDDigest[:16]

		var mirID string
		related := []string{}
		if mirrorSet[p.PairKey] {
			mirIDDigest, err := wire.SeedDigest(cfg.Seed, "uxpanel/pres-id/v1/1/"+p.PairKey)
			if err != nil {
				return Schedule{}, err
			}
			mirID = "pres_" + mirIDDigest[:16]
			related = []string{mirID}
		}

		primPres, primKey, err := makePresentationPair(cfg.Seed, p, primID, treatFirst, false, "", related)
		if err != nil {
			return Schedule{}, err
		}
		presentations = append(presentations, primPres)
		keys = append(keys, primKey)

		if mirrorSet[p.PairKey] {
			mirPres, mirKey, err := makePresentationPair(cfg.Seed, p, mirID, !treatFirst, true, primID, []string{primID})
			if err != nil {
				return Schedule{}, err
			}
			presentations = append(presentations, mirPres)
			keys = append(keys, mirKey)
		}
	}

	// Order presentations and keys by opaque PresentationID so position in the
	// exported list never reveals pairing, track, or mirror status.
	slices.SortFunc(presentations, func(a, b BlindedPresentation) int {
		return cmp.Compare(a.PresentationID, b.PresentationID)
	})
	slices.SortFunc(keys, func(a, b BlindingKey) int {
		return cmp.Compare(a.PresentationID, b.PresentationID)
	})

	actualBP := floorRatioBP(mirrorTarget, int64(len(sorted)))
	return Schedule{
		Seed:            cfg.Seed,
		RootPairCount:   int64(len(sorted)),
		MirrorPairCount: mirrorTarget,
		ActualMirrorBP:  actualBP,
		Presentations:   presentations,
		Keys:            keys,
	}, nil
}

func makePresentationPair(
	seed uint64,
	p PairSpec,
	presID string,
	treatFirst bool,
	isMirror bool,
	mirrorOf string,
	related []string,
) (BlindedPresentation, BlindingKey, error) {
	keyADig, err := wire.SeedDigest(seed, "uxpanel/art-key/v1/"+presID+"/a")
	if err != nil {
		return BlindedPresentation{}, BlindingKey{}, err
	}
	keyBDig, err := wire.SeedDigest(seed, "uxpanel/art-key/v1/"+presID+"/b")
	if err != nil {
		return BlindedPresentation{}, BlindingKey{}, err
	}

	slotA, slotB := RoleTreatment, RoleBaseline
	capsA := sortCaptures(cloneCaptures(p.TreatmentCaptures))
	capsB := sortCaptures(cloneCaptures(p.BaselineCaptures))
	if !treatFirst {
		slotA, slotB = RoleBaseline, RoleTreatment
		capsA, capsB = capsB, capsA
	}

	pres := BlindedPresentation{
		Kind:           KindBlindedPresentation,
		PresentationID: presID,
		TaskTrack:      p.TaskTrack,
		Prompt:         p.Prompt,
		SideA: SideBundle{
			Label:       LabelSlotA,
			ArtifactKey: "art_" + keyADig[:16],
			Captures:    capsA,
		},
		SideB: SideBundle{
			Label:       LabelSlotB,
			ArtifactKey: "art_" + keyBDig[:16],
			Captures:    capsB,
		},
		Notes: "",
	}
	if err := ValidateBlindedPresentation(pres, p, related); err != nil {
		return BlindedPresentation{}, BlindingKey{}, err
	}
	key := BlindingKey{
		Kind:                   KindBlindingKey,
		PresentationID:         presID,
		PairKey:                p.PairKey,
		TaskTrack:              p.TaskTrack,
		SlotA:                  slotA,
		SlotB:                  slotB,
		IsMirror:               isMirror,
		MirrorOfPresentationID: mirrorOf,
	}
	if err := key.Validate(); err != nil {
		return BlindedPresentation{}, BlindingKey{}, err
	}
	return pres, key, nil
}

func sortCaptures(in []Capture) []Capture {
	slices.SortFunc(in, func(a, b Capture) int {
		return cmp.Compare(a.Surface, b.Surface)
	})
	return in
}

// ceilRatioBP returns ceil(n * rateBP / 10000) using exact math/big arithmetic.
func ceilRatioBP(n, rateBP int64) (int64, error) {
	if n <= 0 || rateBP <= 0 {
		return 0, nil
	}
	num := new(big.Int).Mul(big.NewInt(n), big.NewInt(rateBP))
	den := big.NewInt(wire.BasisPointsScale)
	num.Add(num, new(big.Int).Sub(den, big.NewInt(1)))
	q := new(big.Int).Quo(num, den)
	if !q.IsInt64() {
		return 0, fmt.Errorf("%w: ceilRatioBP(%d, %d)", ErrOverflow, n, rateBP)
	}
	res := q.Int64()
	if res > n {
		res = n
	}
	return res, nil
}

// floorRatioBP returns floor(num * 10000 / den) using exact math/big arithmetic.
func floorRatioBP(num, den int64) int64 {
	if den <= 0 || num <= 0 {
		return 0
	}
	n := new(big.Int).Mul(big.NewInt(num), big.NewInt(wire.BasisPointsScale))
	return new(big.Int).Quo(n, big.NewInt(den)).Int64()
}
