package registry

import (
	"fmt"
	"slices"
	"strings"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

// CoverageOptions configures exact inventory and balance invariants verified by
// VerifyCoverage against any populated wire.Registry.
type CoverageOptions struct {
	ExpectedRoots               int
	ExpectedCaseConditions      int
	MinConditionControls        int
	MinControlsPerCondition     int
	ExpectedCaseIDs             []string
	ExpectedCaseFamilies        map[string]string
	ExpectedCaseDomains         map[string]string
	ExpectedDomainCounts        map[string]int
	ExpectedDomainConditions    map[string][]string
	ExpectedTierCountsPerDomain map[string]int
	ExpectedSplit               string
	EnforceMLFlag               bool
	RequireUniqueControlIDs     bool
	RequireCoreControlKinds     bool
}

// CoverageReport summarizes exact deterministic coverage counts and digests for
// a verified wire.Registry. Contains only integers, strings, sorted slices, and
// maps (no floating-point values; strictly wire.CanonicalMarshal-safe).
type CoverageReport struct {
	SuiteSHA             string                    `json:"suite_sha"`
	RootCount            int                       `json:"root_count"`
	FamilyCount          int                       `json:"family_count"`
	CaseConditionCount   int                       `json:"case_condition_count"`
	ControlRunCount      int                       `json:"control_run_count"`
	MinControlsObserved  int                       `json:"min_controls_observed"`
	MaxControlsObserved  int                       `json:"max_controls_observed"`
	CasesPerDomain       map[string]int            `json:"cases_per_domain"`
	ConditionsPerDomain  map[string]int            `json:"conditions_per_domain"`
	ControlsPerDomain    map[string]int            `json:"controls_per_domain"`
	ControlsPerCondition map[string]int            `json:"controls_per_condition"`
	ControlsPerKind      map[string]int            `json:"controls_per_kind"`
	TiersPerDomain       map[string]map[string]int `json:"tiers_per_domain"`
	MLCaseCount          int                       `json:"ml_case_count"`
	NonMLCaseCount       int                       `json:"non_ml_case_count"`
	CaseIDs              []string                  `json:"case_ids"`
	FamilyIDs            []string                  `json:"family_ids"`
}

var q0DomainPrefixes = []struct {
	prefix string
	domain string
}{
	{prefix: "a", domain: wire.DomainAgreement},
	{prefix: "g", domain: wire.DomainGraph},
	{prefix: "m", domain: wire.DomainML},
	{prefix: "r", domain: wire.DomainFariRead},
	{prefix: "s", domain: wire.DomainSystems},
	{prefix: "u", domain: wire.DomainUX},
	{prefix: "w", domain: wire.DomainFariWrite},
}

// ExpectedQ0CaseIDs returns a fresh sorted slice of all 70 Q0 case IDs
// (a01..a10, g01..g10, m01..m10, r01..r10, s01..s10, u01..u10, w01..w10).
func ExpectedQ0CaseIDs() []string {
	out := make([]string, 0, ExpectedQ0Roots)
	for _, dp := range q0DomainPrefixes {
		for i := 1; i <= 10; i++ {
			out = append(out, fmt.Sprintf("%s%02d", dp.prefix, i))
		}
	}
	slices.Sort(out)
	return out
}

// ExpectedQ0CaseFamilies returns a fresh map pinning each of the 70 accepted Q0
// case IDs to its exact canonical root family ID ("fam_<case_id>").
func ExpectedQ0CaseFamilies() map[string]string {
	out := make(map[string]string, ExpectedQ0Roots)
	for _, cid := range ExpectedQ0CaseIDs() {
		out[cid] = "fam_" + cid
	}
	out[SmokeCaseID] = wire.A01FamilyID
	return out
}

// ExpectedQ0CaseDomains returns a fresh map pinning each of the 70 accepted Q0
// case IDs to its canonical domain.
func ExpectedQ0CaseDomains() map[string]string {
	out := make(map[string]string, ExpectedQ0Roots)
	for _, dp := range q0DomainPrefixes {
		for i := 1; i <= 10; i++ {
			out[fmt.Sprintf("%s%02d", dp.prefix, i)] = dp.domain
		}
	}
	return out
}

// DefaultQ0CoverageOptions returns the exact D16 Coverage70 verification options.
func DefaultQ0CoverageOptions() CoverageOptions {
	domCounts := make(map[string]int, 7)
	domConds := make(map[string][]string, 7)
	for _, d := range wire.ValidDomains() {
		domCounts[d] = 10
		if d == wire.DomainFariRead || d == wire.DomainFariWrite {
			domConds[d] = []string{wire.ConditionCold, wire.ConditionGrounded}
		} else {
			domConds[d] = []string{wire.ConditionBase}
		}
	}
	return CoverageOptions{
		ExpectedRoots:            ExpectedQ0Roots,
		ExpectedCaseConditions:   ExpectedQ0CaseConditions,
		MinConditionControls:     MinQ0ConditionControls,
		MinControlsPerCondition:  MinControlsPerCondition,
		ExpectedCaseIDs:          ExpectedQ0CaseIDs(),
		ExpectedCaseFamilies:     ExpectedQ0CaseFamilies(),
		ExpectedCaseDomains:      ExpectedQ0CaseDomains(),
		ExpectedDomainCounts:     domCounts,
		ExpectedDomainConditions: domConds,
		ExpectedTierCountsPerDomain: map[string]int{
			wire.TierTrivial:  2,
			wire.TierStandard: 3,
			wire.TierComplex:  3,
			wire.TierCritical: 2,
		},
		ExpectedSplit:           wire.SplitCalibration,
		EnforceMLFlag:           true,
		RequireUniqueControlIDs: true,
		RequireCoreControlKinds: true,
	}
}

type itemKeyClaim struct {
	owner          string
	caseID         string
	packetSHA      string
	sharedGrounded bool // true iff claimed by a non-sibling ConditionGrounded control with SiblingPacket != nil
}

// VerifyCoverage verifies all root, family, case-condition, non-overlapping ID,
// tier-mix, ML-flag, and condition-level control invariants for reg.
func VerifyCoverage(reg *wire.Registry, opts CoverageOptions) (CoverageReport, error) {
	if reg == nil {
		return CoverageReport{}, fmt.Errorf("%w: nil registry", ErrInvalidShard)
	}
	if err := reg.VerifyUnique(); err != nil {
		return CoverageReport{}, err
	}

	packs := reg.AllPacks()
	suiteSHA, err := ComputeSuiteDigest(packs)
	if err != nil {
		return CoverageReport{}, fmt.Errorf("coverage suite digest: %w", err)
	}

	rep := CoverageReport{
		SuiteSHA:             suiteSHA,
		CasesPerDomain:       make(map[string]int),
		ConditionsPerDomain:  make(map[string]int),
		ControlsPerDomain:    make(map[string]int),
		ControlsPerCondition: make(map[string]int),
		ControlsPerKind:      make(map[string]int),
		TiersPerDomain:       make(map[string]map[string]int),
		CaseIDs:              make([]string, 0, len(packs)),
		FamilyIDs:            make([]string, 0, len(packs)),
	}

	seenCases := make(map[string]bool, len(packs))
	seenCaseFamily := make(map[string]string, len(packs))
	seenCaseDomain := make(map[string]string, len(packs))
	seenFamilies := make(map[string]string, len(packs))
	seenHandles := make(map[string]string, len(packs)*2)
	seenItemKeys := make(map[string]itemKeyClaim, len(packs)*2)
	seenControlIDs := make(map[string]string, len(packs)*6)

	for _, p := range packs {
		cid := p.Case.ID
		fid := p.Case.FamilyID
		dom := p.Case.Domain
		if strings.TrimSpace(cid) == "" || strings.TrimSpace(fid) == "" {
			return CoverageReport{}, fmt.Errorf("%w: pack missing case_id %q or family_id %q", ErrMissingFamily, cid, fid)
		}
		if seenCases[cid] {
			return CoverageReport{}, fmt.Errorf("%w: %q", ErrDuplicateCase, cid)
		}
		seenCases[cid] = true
		seenCaseFamily[cid] = fid
		seenCaseDomain[cid] = dom

		if prev, dup := seenFamilies[fid]; dup {
			return CoverageReport{}, fmt.Errorf("%w: family %q used by both %q and %q", ErrDuplicateFamily, fid, prev, cid)
		}
		seenFamilies[fid] = cid

		for _, h := range []struct {
			kind string
			val  string
		}{{"packet_handle", p.PacketHandle}, {"oracle_handle", p.OracleHandle}} {
			if prev, dup := seenHandles[h.val]; dup {
				return CoverageReport{}, fmt.Errorf("%w: %s %q shared by %q and %q", ErrDuplicateBinding, h.kind, h.val, prev, cid)
			}
			seenHandles[h.val] = cid
		}
		if prev, dup := seenItemKeys[p.Packet.ItemKey]; dup {
			return CoverageReport{}, fmt.Errorf("%w: item_key %q shared by %q and %q", ErrDuplicateBinding, p.Packet.ItemKey, prev.owner, cid)
		}
		seenItemKeys[p.Packet.ItemKey] = itemKeyClaim{
			owner:     cid,
			caseID:    cid,
			packetSHA: p.Case.PacketSHA,
		}

		if opts.ExpectedSplit != "" && p.Case.Split != opts.ExpectedSplit {
			return CoverageReport{}, fmt.Errorf("%w: case %q split %q != %q", ErrCoverageMismatch, cid, p.Case.Split, opts.ExpectedSplit)
		}
		if opts.EnforceMLFlag {
			wantML := dom == wire.DomainML
			if p.Case.TouchesML != wantML {
				return CoverageReport{}, fmt.Errorf("%w: case %q (domain %q) touches_ml=%v != %v", ErrCoverageMismatch, cid, dom, p.Case.TouchesML, wantML)
			}
		}
		if p.Case.TouchesML {
			rep.MLCaseCount++
		} else {
			rep.NonMLCaseCount++
		}

		// Validate declared conditions for this case (unique, non-empty, matching domain spec).
		if len(p.Case.Conditions) == 0 {
			return CoverageReport{}, fmt.Errorf("%w: case %q has no declared conditions", ErrCoverageMismatch, cid)
		}
		condSet := make(map[string]bool, len(p.Case.Conditions))
		sortedConds := make([]string, 0, len(p.Case.Conditions))
		for _, cond := range p.Case.Conditions {
			if condSet[cond] {
				return CoverageReport{}, fmt.Errorf("%w: case %q duplicates condition %q", ErrDuplicateBinding, cid, cond)
			}
			condSet[cond] = true
			sortedConds = append(sortedConds, cond)
		}
		slices.Sort(sortedConds)
		if wantConds, ok := opts.ExpectedDomainConditions[dom]; ok {
			wantSorted := slices.Clone(wantConds)
			slices.Sort(wantSorted)
			if !slices.Equal(sortedConds, wantSorted) {
				return CoverageReport{}, fmt.Errorf("%w: case %q (domain %q) conditions %v != %v", ErrCoverageMismatch, cid, dom, sortedConds, wantSorted)
			}
		}

		// Tally controls per condition and verify non-overlapping sibling item keys / control IDs.
		ctrlCountByCond := make(map[string]int, len(sortedConds))
		ctrlKindsByCond := make(map[string]map[string]bool, len(sortedConds))
		for _, cond := range sortedConds {
			ctrlKindsByCond[cond] = make(map[string]bool)
		}
		seenCaseCtrl := make(map[string]bool, len(p.Controls))
		for _, ctrl := range p.Controls {
			if seenCaseCtrl[ctrl.ControlID] {
				return CoverageReport{}, fmt.Errorf("%w: case %q duplicate control_id %q", ErrDuplicateBinding, cid, ctrl.ControlID)
			}
			seenCaseCtrl[ctrl.ControlID] = true
			if opts.RequireUniqueControlIDs {
				if prev, dup := seenControlIDs[ctrl.ControlID]; dup {
					return CoverageReport{}, fmt.Errorf("%w: control_id %q shared by %q and %q", ErrDuplicateBinding, ctrl.ControlID, prev, cid)
				}
				seenControlIDs[ctrl.ControlID] = cid
			}
			if !condSet[ctrl.Condition] {
				return CoverageReport{}, fmt.Errorf("%w: case %q control %q uses undeclared condition %q", ErrCoverageMismatch, cid, ctrl.ControlID, ctrl.Condition)
			}
			if ctrl.SiblingPacket != nil {
				owner := cid + "/" + ctrl.ControlID
				isSharedGrounded := ctrl.ControlKind != wire.ControlSibling && ctrl.Condition == wire.ConditionGrounded
				if prev, dup := seenItemKeys[ctrl.SiblingPacket.ItemKey]; dup {
					if !(isSharedGrounded && prev.sharedGrounded && prev.caseID == cid && ctrl.PacketSHA != "" && prev.packetSHA == ctrl.PacketSHA) {
						return CoverageReport{}, fmt.Errorf("%w: sibling item_key %q shared by %q and %q", ErrDuplicateBinding, ctrl.SiblingPacket.ItemKey, prev.owner, owner)
					}
				} else {
					seenItemKeys[ctrl.SiblingPacket.ItemKey] = itemKeyClaim{
						owner:          owner,
						caseID:         cid,
						packetSHA:      ctrl.PacketSHA,
						sharedGrounded: isSharedGrounded,
					}
				}
			}
			ctrlCountByCond[ctrl.Condition]++
			ctrlKindsByCond[ctrl.Condition][ctrl.ControlKind] = true
			rep.ControlsPerCondition[ctrl.Condition]++
			rep.ControlsPerKind[ctrl.ControlKind]++
			rep.ControlsPerDomain[dom]++
			rep.ControlRunCount++
		}

		for _, cond := range sortedConds {
			n := ctrlCountByCond[cond]
			if rep.CaseConditionCount == 0 || n < rep.MinControlsObserved {
				rep.MinControlsObserved = n
			}
			if n > rep.MaxControlsObserved {
				rep.MaxControlsObserved = n
			}
			if opts.MinControlsPerCondition > 0 && n < opts.MinControlsPerCondition {
				return CoverageReport{}, fmt.Errorf("%w: case %q condition %q has %d controls < %d", ErrCoverageMismatch, cid, cond, n, opts.MinControlsPerCondition)
			}
			if opts.RequireCoreControlKinds {
				kinds := ctrlKindsByCond[cond]
				hasMutant := kinds[wire.ControlMutant] || kinds[wire.ControlFatalMutant]
				if !kinds[wire.ControlGold] || !hasMutant || !kinds[wire.ControlSibling] {
					return CoverageReport{}, fmt.Errorf("%w: case %q condition %q missing core control kind (gold=%v mutant=%v sibling=%v)",
						ErrCoverageMismatch, cid, cond, kinds[wire.ControlGold], hasMutant, kinds[wire.ControlSibling])
				}
			}
			rep.CaseConditionCount++
			rep.ConditionsPerDomain[dom]++
		}

		rep.CasesPerDomain[dom]++
		if rep.TiersPerDomain[dom] == nil {
			rep.TiersPerDomain[dom] = make(map[string]int)
		}
		rep.TiersPerDomain[dom][p.Case.Tier]++
		rep.CaseIDs = append(rep.CaseIDs, cid)
		rep.FamilyIDs = append(rep.FamilyIDs, fid)
	}

	slices.Sort(rep.CaseIDs)
	slices.Sort(rep.FamilyIDs)
	rep.RootCount = len(rep.CaseIDs)
	rep.FamilyCount = len(rep.FamilyIDs)

	if len(opts.ExpectedCaseIDs) > 0 {
		sortedWant := slices.Clone(opts.ExpectedCaseIDs)
		slices.Sort(sortedWant)
		wantSet := make(map[string]bool, len(sortedWant))
		for _, want := range sortedWant {
			wantSet[want] = true
			if !seenCases[want] {
				return CoverageReport{}, fmt.Errorf("%w: %q not registered", ErrMissingFamily, want)
			}
		}
		for _, got := range rep.CaseIDs {
			if !wantSet[got] {
				return CoverageReport{}, fmt.Errorf("%w: %q", ErrUnexpectedCase, got)
			}
		}
	}
	if len(opts.ExpectedCaseFamilies) > 0 {
		wantIDs := make([]string, 0, len(opts.ExpectedCaseFamilies))
		wantFamOwners := make(map[string]string, len(opts.ExpectedCaseFamilies))
		for cid, wantFam := range opts.ExpectedCaseFamilies {
			if strings.TrimSpace(cid) == "" || strings.TrimSpace(wantFam) == "" {
				return CoverageReport{}, fmt.Errorf("%w: empty entry in ExpectedCaseFamilies (%q -> %q)", ErrInvalidShard, cid, wantFam)
			}
			wantIDs = append(wantIDs, cid)
		}
		slices.Sort(wantIDs)
		for _, cid := range wantIDs {
			wantFam := opts.ExpectedCaseFamilies[cid]
			if prev, dup := wantFamOwners[wantFam]; dup {
				return CoverageReport{}, fmt.Errorf("%w: duplicate expected family %q for %q and %q", ErrInvalidShard, wantFam, prev, cid)
			}
			wantFamOwners[wantFam] = cid
			if !seenCases[cid] {
				return CoverageReport{}, fmt.Errorf("%w: case %q (expected family %q) not registered", ErrMissingFamily, cid, wantFam)
			}
			if gotFam := seenCaseFamily[cid]; gotFam != wantFam {
				return CoverageReport{}, fmt.Errorf("%w: case %q family_id %q != expected %q", ErrMissingFamily, cid, gotFam, wantFam)
			}
		}
		for _, got := range rep.CaseIDs {
			if _, ok := opts.ExpectedCaseFamilies[got]; !ok {
				return CoverageReport{}, fmt.Errorf("%w: %q", ErrUnexpectedCase, got)
			}
		}
	}
	if len(opts.ExpectedCaseDomains) > 0 {
		wantIDs := make([]string, 0, len(opts.ExpectedCaseDomains))
		for cid := range opts.ExpectedCaseDomains {
			wantIDs = append(wantIDs, cid)
		}
		slices.Sort(wantIDs)
		for _, cid := range wantIDs {
			wantDom := opts.ExpectedCaseDomains[cid]
			if !seenCases[cid] {
				return CoverageReport{}, fmt.Errorf("%w: case %q (expected domain %q) not registered", ErrMissingFamily, cid, wantDom)
			}
			if gotDom := seenCaseDomain[cid]; gotDom != wantDom {
				return CoverageReport{}, fmt.Errorf("%w: case %q domain %q != expected %q", ErrCoverageMismatch, cid, gotDom, wantDom)
			}
		}
		for _, got := range rep.CaseIDs {
			if _, ok := opts.ExpectedCaseDomains[got]; !ok {
				return CoverageReport{}, fmt.Errorf("%w: %q", ErrUnexpectedCase, got)
			}
		}
	}
	if opts.ExpectedRoots > 0 && rep.RootCount != opts.ExpectedRoots {
		return CoverageReport{}, fmt.Errorf("%w: root count %d != %d", ErrCoverageMismatch, rep.RootCount, opts.ExpectedRoots)
	}
	if rep.FamilyCount != rep.RootCount {
		return CoverageReport{}, fmt.Errorf("%w: family count %d != root count %d", ErrDuplicateFamily, rep.FamilyCount, rep.RootCount)
	}
	if opts.ExpectedCaseConditions > 0 && rep.CaseConditionCount != opts.ExpectedCaseConditions {
		return CoverageReport{}, fmt.Errorf("%w: case-condition count %d != %d", ErrCoverageMismatch, rep.CaseConditionCount, opts.ExpectedCaseConditions)
	}
	if opts.MinConditionControls > 0 && rep.ControlRunCount < opts.MinConditionControls {
		return CoverageReport{}, fmt.Errorf("%w: condition-level control count %d < %d", ErrCoverageMismatch, rep.ControlRunCount, opts.MinConditionControls)
	}
	if len(opts.ExpectedDomainCounts) > 0 {
		wantDoms := make([]string, 0, len(opts.ExpectedDomainCounts))
		for dom := range opts.ExpectedDomainCounts {
			wantDoms = append(wantDoms, dom)
		}
		slices.Sort(wantDoms)
		for _, dom := range wantDoms {
			wantCount := opts.ExpectedDomainCounts[dom]
			if rep.CasesPerDomain[dom] != wantCount {
				return CoverageReport{}, fmt.Errorf("%w: domain %q case count %d != %d", ErrCoverageMismatch, dom, rep.CasesPerDomain[dom], wantCount)
			}
		}
		gotDoms := make([]string, 0, len(rep.CasesPerDomain))
		for dom := range rep.CasesPerDomain {
			gotDoms = append(gotDoms, dom)
		}
		slices.Sort(gotDoms)
		for _, dom := range gotDoms {
			if _, ok := opts.ExpectedDomainCounts[dom]; !ok {
				return CoverageReport{}, fmt.Errorf("%w: unexpected domain %q", ErrUnexpectedCase, dom)
			}
		}
	}
	if len(opts.ExpectedTierCountsPerDomain) > 0 {
		doms := make([]string, 0, len(rep.TiersPerDomain))
		for dom := range rep.TiersPerDomain {
			doms = append(doms, dom)
		}
		slices.Sort(doms)
		tiers := make([]string, 0, len(opts.ExpectedTierCountsPerDomain))
		for tier := range opts.ExpectedTierCountsPerDomain {
			tiers = append(tiers, tier)
		}
		slices.Sort(tiers)
		for _, dom := range doms {
			tierMap := rep.TiersPerDomain[dom]
			for _, tier := range tiers {
				wantN := opts.ExpectedTierCountsPerDomain[tier]
				if tierMap[tier] != wantN {
					return CoverageReport{}, fmt.Errorf("%w: domain %q tier %q count %d != %d", ErrCoverageMismatch, dom, tier, tierMap[tier], wantN)
				}
			}
		}
	}

	return rep, nil
}
