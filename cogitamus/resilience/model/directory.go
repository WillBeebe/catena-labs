package model

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/WillBeebe/catena-labs/cogitamus/resilience/model/internal/modelw5"
)

// ModelIdentity uniquely identifies a pinned model artifact and deployment slot.
type ModelIdentity struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Version       string `json:"version,omitempty"`
	Wrapper       string `json:"wrapper,omitempty"`
	WeightsDigest string `json:"weights_digest,omitempty"`
}

// ModelCard describes an available model, its capabilities, cost/latency profile,
// and its FailureDomain for resilient diversity selection.
type ModelCard struct {
	Identity         ModelIdentity     `json:"identity"`
	Domain           FailureDomain     `json:"domain"`
	Capabilities     []Capability      `json:"capabilities"`
	MaxContextTokens int               `json:"max_context_tokens,omitempty"`
	MaxOutputTokens  int               `json:"max_output_tokens,omitempty"`
	CostPer1KTokens  float64           `json:"cost_per_1k_tokens,omitempty"`
	TypicalLatency   time.Duration     `json:"typical_latency,omitempty"`
	Local            bool              `json:"local,omitempty"`
	Disabled         bool              `json:"disabled,omitempty"`
	Metadata         map[string]string `json:"metadata,omitempty"`
}

// Clone returns a deep copy of c.
func (c ModelCard) Clone() ModelCard {
	cp := c
	cp.Capabilities = slices.Clone(c.Capabilities)
	if c.Metadata != nil {
		cp.Metadata = maps.Clone(c.Metadata)
	}
	return cp
}

// HasCapability reports whether c advertises cap.
func (c ModelCard) HasCapability(cap Capability) bool {
	want := Capability(normalizeToken(string(cap)))
	for _, have := range c.Capabilities {
		if Capability(normalizeToken(string(have))) == want {
			return true
		}
	}
	return false
}

// Validate checks that c has a valid identity and non-negative numeric bounds.
func (c ModelCard) Validate() error {
	hasWeights := c.Identity.WeightsDigest != ""
	var weightsErr error
	if hasWeights {
		_, weightsErr = NormalizeSHA256(c.Identity.WeightsDigest)
	}
	hasEmptyCap := false
	for _, cap := range c.Capabilities {
		if strings.TrimSpace(string(cap)) == "" {
			hasEmptyCap = true
			break
		}
	}
	res, err := modelw5.TryValidateModelCard(
		strings.TrimSpace(c.Identity.ID) == "",
		strings.TrimSpace(c.Identity.Name) == "",
		hasWeights,
		weightsErr == nil,
		int64(c.MaxContextTokens),
		int64(c.MaxOutputTokens),
		packF64(c.CostPer1KTokens),
		int64(c.TypicalLatency),
		hasEmptyCap,
	)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidModelCard, err)
	}
	if !res.Ok {
		switch res.Err {
		case 1:
			return fmt.Errorf("%w: identity id or name required", ErrInvalidModelCard)
		case 2:
			return fmt.Errorf("%w: invalid weights_digest: %v", ErrInvalidModelCard, weightsErr)
		case 3:
			return fmt.Errorf("%w: token capacities must be non-negative", ErrInvalidModelCard)
		case 4:
			return fmt.Errorf("%w: cost_per_1k_tokens must be finite and non-negative", ErrInvalidModelCard)
		case 5:
			return fmt.Errorf("%w: typical_latency must be non-negative", ErrInvalidModelCard)
		case 6:
			return fmt.Errorf("%w: empty capability entry", ErrInvalidModelCard)
		default:
			return fmt.Errorf("%w: invalid model card", ErrInvalidModelCard)
		}
	}
	return nil
}

// Matches reports whether c is enabled and satisfies all constraints in req.
func (c ModelCard) Matches(req ModelRequirement) bool {
	hasAllReqCaps := true
	for _, cap := range req.Capabilities {
		if !c.HasCapability(cap) {
			hasAllReqCaps = false
			break
		}
	}
	dom := c.Domain.Normalize()
	ok, err := modelw5.TryCardMatchesRequirement(modelw5.MatchReq{
		Disabled:             c.Disabled,
		HasAllReqCaps:        hasAllReqCaps,
		RequireJson:          req.RequireJSON,
		HasJsonCap:           c.HasCapability(CapabilityStructuredJSON),
		RequireSeed:          req.RequireSeedSupport,
		HasSeedCap:           c.HasCapability(CapabilityDeterministicSeed),
		MinContextTokens:     int64(req.MinContextTokens),
		CardMaxContextTokens: int64(c.MaxContextTokens),
		MinOutputTokens:      int64(req.MinOutputTokens),
		CardMaxOutputTokens:  int64(c.MaxOutputTokens),
		MaxCostPer1k:         packF64(req.MaxCostPer1KTokens),
		CardCostPer1k:        packF64(c.CostPer1KTokens),
		MaxLatencyNs:         int64(req.MaxLatency),
		CardLatencyNs:        int64(c.TypicalLatency),
		RequireLocal:         req.RequireLocal,
		CardLocal:            c.Local,
		HasAllowedProviders:  len(req.AllowedProviders) > 0,
		InAllowedProviders:   len(req.AllowedProviders) > 0 && containsNormalizedToken(req.AllowedProviders, dom.Provider),
		InExcludedProviders:  containsNormalizedToken(req.ExcludedProviders, dom.Provider),
		InExcludedFamilies:   containsNormalizedToken(req.ExcludedFamilies, dom.ModelFamily),
		InExcludedEndpoints:  containsNormalizedEndpoint(req.ExcludedEndpoints, dom.ServiceEndpoint),
		InExcludedClusters:   containsNormalizedToken(req.ExcludedClusters, dom.HostCluster),
	})
	if err != nil {
		return false
	}
	return ok
}

func containsNormalizedToken(list []string, target string) bool {
	if target == "" {
		return false
	}
	for _, item := range list {
		if normalizeToken(item) == target {
			return true
		}
	}
	return false
}

func containsNormalizedEndpoint(list []string, target string) bool {
	if target == "" {
		return false
	}
	for _, item := range list {
		if normalizeEndpoint(item) == target {
			return true
		}
	}
	return false
}

// ModelDirectory is a concurrency-safe registry of ModelCards supporting
// deterministic selection and fail-closed FailureDomain diversity guarantees.
type ModelDirectory struct {
	mu    sync.RWMutex
	cards map[string]ModelCard
}

// NewModelDirectory constructs a ModelDirectory initialized with cards.
func NewModelDirectory(cards ...ModelCard) (*ModelDirectory, error) {
	d := &ModelDirectory{
		cards: make(map[string]ModelCard, len(cards)),
	}
	for _, c := range cards {
		if err := d.Register(c); err != nil {
			return nil, err
		}
	}
	return d, nil
}

// Register validates and stores card in d. Duplicate ModelIdentity.ID values fail closed.
func (d *ModelDirectory) Register(card ModelCard) error {
	if err := card.Validate(); err != nil {
		return err
	}
	cp := card.Clone()
	cp.Identity.ID = strings.TrimSpace(cp.Identity.ID)
	cp.Identity.Name = strings.TrimSpace(cp.Identity.Name)
	if cp.Identity.ID == "" {
		cp.Identity.ID = cp.Identity.Name
	}
	if cp.Identity.Name == "" {
		cp.Identity.Name = cp.Identity.ID
	}
	if cp.Identity.WeightsDigest != "" {
		norm, err := NormalizeSHA256(cp.Identity.WeightsDigest)
		if err != nil {
			return err
		}
		cp.Identity.WeightsDigest = norm
	}

	d.mu.Lock()
	defer d.mu.Unlock()
	if d.cards == nil {
		d.cards = make(map[string]ModelCard)
	}
	if _, exists := d.cards[cp.Identity.ID]; exists {
		return fmt.Errorf("%w: %s", ErrDuplicateModel, cp.Identity.ID)
	}
	d.cards[cp.Identity.ID] = cp
	return nil
}

// Get retrieves a clone of the ModelCard registered under id.
func (d *ModelDirectory) Get(id string) (ModelCard, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	c, ok := d.cards[strings.TrimSpace(id)]
	if !ok {
		return ModelCard{}, fmt.Errorf("%w: %s", ErrModelNotFound, id)
	}
	return c.Clone(), nil
}

// SetDisabled toggles the disabled state of the model registered under id.
func (d *ModelDirectory) SetDisabled(id string, disabled bool) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	key := strings.TrimSpace(id)
	c, ok := d.cards[key]
	if !ok {
		return fmt.Errorf("%w: %s", ErrModelNotFound, id)
	}
	c.Disabled = disabled
	d.cards[key] = c
	return nil
}

// List returns clones of all registered cards sorted deterministically by ID.
func (d *ModelDirectory) List() []ModelCard {
	d.mu.RLock()
	defer d.mu.RUnlock()
	out := make([]ModelCard, 0, len(d.cards))
	for _, c := range d.cards {
		out = append(out, c.Clone())
	}
	slices.SortFunc(out, func(a, b ModelCard) int {
		return cmp.Compare(a.Identity.ID, b.Identity.ID)
	})
	return out
}

// Select returns the best-ranked enabled ModelCard matching req.
func (d *ModelDirectory) Select(req ModelRequirement) (ModelCard, error) {
	if err := req.Validate(); err != nil {
		return ModelCard{}, err
	}
	candidates := d.matchingCandidates(req)
	if len(candidates) == 0 {
		return ModelCard{}, fmt.Errorf("%w: no registered model satisfies requirement", ErrModelNotFound)
	}
	return candidates[0].Clone(), nil
}

// SelectDiversePair returns two enabled models satisfying req whose FailureDomains
// are complete and strictly disjoint across Provider, ServiceEndpoint, ModelFamily,
// and HostCluster.
func (d *ModelDirectory) SelectDiversePair(req ModelRequirement) (ModelCard, ModelCard, error) {
	pair, err := d.SelectDiverseSet(req, 2)
	if err != nil {
		return ModelCard{}, ModelCard{}, err
	}
	return pair[0], pair[1], nil
}

// SelectDiverseSet returns count enabled models satisfying req whose FailureDomains
// are all complete and pairwise disjoint across Provider, ServiceEndpoint,
// ModelFamily, and HostCluster. Fails closed with ErrNoDiverseFailureDomain if
// fewer than count mutually independent models exist.
func (d *ModelDirectory) SelectDiverseSet(req ModelRequirement, count int) ([]ModelCard, error) {
	if err := req.Validate(); err != nil {
		return nil, err
	}
	if count < 1 {
		return nil, fmt.Errorf("%w: count must be >= 1, got %d", ErrInvalidRequirement, count)
	}
	matched := d.matchingCandidates(req)
	if len(matched) == 0 {
		return nil, fmt.Errorf("%w: %w: no models match requirement", ErrNoDiverseFailureDomain, ErrModelNotFound)
	}

	eligible := make([]ModelCard, 0, len(matched))
	var incompleteReasons []string
	for _, c := range matched {
		if err := c.Domain.ValidateForDiversity(); err != nil {
			incompleteReasons = append(incompleteReasons, fmt.Sprintf("%s (%v)", c.Identity.ID, err))
			continue
		}
		eligible = append(eligible, c)
	}
	if len(eligible) < count {
		if len(incompleteReasons) > 0 {
			return nil, fmt.Errorf("%w: need %d models with complete failure domains, have %d (excluded incomplete: %s)",
				ErrNoDiverseFailureDomain, count, len(eligible), strings.Join(incompleteReasons, "; "))
		}
		return nil, fmt.Errorf("%w: need %d models, only %d match requirement",
			ErrNoDiverseFailureDomain, count, len(eligible))
	}

	if count == 1 {
		return []ModelCard{eligible[0].Clone()}, nil
	}

	if len(eligible) <= 128 && count <= 32 {
		keys := internDomainKeys(eligible)
		sel, err := modelw5.TrySelectDiverseSubset(keys, int64(count))
		if err == nil && sel.Status == 1 {
			out := make([]ModelCard, len(sel.Indices))
			for i, idx := range sel.Indices {
				out[i] = eligible[idx].Clone()
			}
			return out, nil
		}
		if err == nil && sel.Status == 0 {
			return nil, fmt.Errorf("%w: candidates share Provider, ServiceEndpoint, ModelFamily, or HostCluster", ErrNoDiverseFailureDomain)
		}
	}

	chosen := make([]ModelCard, 0, count)
	if !solveDiverseSubsetFallback(eligible, 0, count, &chosen) {
		return nil, fmt.Errorf("%w: candidates share Provider, ServiceEndpoint, ModelFamily, or HostCluster", ErrNoDiverseFailureDomain)
	}
	out := make([]ModelCard, len(chosen))
	for i, c := range chosen {
		out[i] = c.Clone()
	}
	return out, nil
}

func (d *ModelDirectory) matchingCandidates(req ModelRequirement) []ModelCard {
	d.mu.RLock()
	defer d.mu.RUnlock()
	candidates := make([]ModelCard, 0, len(d.cards))
	for _, c := range d.cards {
		if c.Matches(req) {
			candidates = append(candidates, c)
		}
	}
	slices.SortFunc(candidates, func(a, b ModelCard) int {
		idCmp := cmp.Compare(a.Identity.ID, b.Identity.ID)
		ord, err := modelw5.TryCompareCandidateRank(
			req.PreferLocal,
			a.Local, b.Local,
			packF64(a.CostPer1KTokens), packF64(b.CostPer1KTokens),
			int64(a.TypicalLatency), int64(b.TypicalLatency),
			int64(idCmp),
		)
		if err != nil {
			return idCmp
		}
		return int(ord)
	})
	return candidates
}

func internDomainKeys(eligible []ModelCard) []modelw5.DomainKey {
	provIDs := make(map[string]int64, len(eligible))
	epIDs := make(map[string]int64, len(eligible))
	famIDs := make(map[string]int64, len(eligible))
	cluIDs := make(map[string]int64, len(eligible))
	intern := func(m map[string]int64, s string) int64 {
		if id, ok := m[s]; ok {
			return id
		}
		id := int64(len(m) + 1)
		m[s] = id
		return id
	}
	keys := make([]modelw5.DomainKey, len(eligible))
	for i, c := range eligible {
		dom := c.Domain.Normalize()
		keys[i] = modelw5.DomainKey{
			ProviderId: intern(provIDs, dom.Provider),
			EndpointId: intern(epIDs, dom.ServiceEndpoint),
			FamilyId:   intern(famIDs, dom.ModelFamily),
			ClusterId:  intern(cluIDs, dom.HostCluster),
		}
	}
	return keys
}

// solveDiverseSubsetFallback preserves unbounded-size parity when eligible > 128,
// count > 32, or the bounded Fari 5 search step budget is exhausted.
func solveDiverseSubsetFallback(eligible []ModelCard, start int, target int, chosen *[]ModelCard) bool {
	if len(*chosen) == target {
		return true
	}
	need := target - len(*chosen)
	if len(eligible)-start < need {
		return false
	}
	compat := func(cand ModelCard) bool {
		for _, existing := range *chosen {
			if _, conflict := cand.Domain.ConflictsWith(existing.Domain); conflict {
				return false
			}
		}
		return true
	}
	compatible := 0
	for i := start; i < len(eligible); i++ {
		if compat(eligible[i]) {
			compatible++
		}
	}
	if compatible < need {
		return false
	}
	for i := start; i < len(eligible); i++ {
		if !compat(eligible[i]) {
			continue
		}
		*chosen = append(*chosen, eligible[i])
		if solveDiverseSubsetFallback(eligible, i+1, target, chosen) {
			return true
		}
		*chosen = (*chosen)[:len(*chosen)-1]
	}
	return false
}
