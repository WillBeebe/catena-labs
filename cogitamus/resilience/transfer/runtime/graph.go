// Package runtime implements Pkg 12 runtime federation replacement schedules,
// canonical SHA-256 replay graph fencing, and constructive reverse-transfer
// tests over lab/resilience/model and lab/resilience/spec.
package runtime

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/WillBeebe/catena-labs/cogitamus/resilience/model"
	"github.com/WillBeebe/catena-labs/cogitamus/resilience/spec"
	"github.com/WillBeebe/catena-labs/cogitamus/resilience/transfer/runtime/internal/runtimew5"
)

var (
	// ErrInvalidGraph indicates a malformed or non-finite ReplayGraph.
	ErrInvalidGraph = errors.New("runtime: invalid replay graph")
	// ErrStale indicates an inherited graph failed version or canonical digest fencing.
	ErrStale = errors.New("runtime: stale replay graph")
	// ErrVersionSkew indicates an inherited graph schema version mismatches the active pod.
	ErrVersionSkew = errors.New("runtime: schema version skew")
	// ErrQuorumLost indicates the federation cannot form a diverse active quorum.
	ErrQuorumLost = errors.New("runtime: diverse federation quorum lost")
	// ErrDigestMismatch indicates a graph's declared StateDigest disagrees with its canonical digest.
	ErrDigestMismatch = errors.New("runtime: state digest mismatch")
)

// ReplayNode represents one bounded prior entry in a canonical replay graph.
type ReplayNode struct {
	ID         string  `json:"id"`
	Label      string  `json:"label"`
	Weight     float64 `json:"weight"`
	Confidence float64 `json:"confidence"`
	Freshness  float64 `json:"freshness"`
}

func boundUTF8(s string, maxBytes int) (bounded string, tooLong bool, validUTF8 bool) {
	validUTF8 = utf8.ValidString(s)
	tooLong = len(s) > maxBytes
	if validUTF8 && !tooLong {
		bounded = s
	}
	return bounded, tooLong, validUTF8
}

func nodeToValidationInput(n ReplayNode) runtimew5.NodeValidationInput {
	idStr, idLong, idUTF8 := boundUTF8(n.ID, spec.MaxIDLen)
	lblStr, lblLong, lblUTF8 := boundUTF8(n.Label, spec.MaxLabelLen)
	return runtimew5.NodeValidationInput{
		Id:             idStr,
		IdTooLong:      idLong,
		IdValidUtf8:    idUTF8,
		Label:          lblStr,
		LabelTooLong:   lblLong,
		LabelValidUtf8: lblUTF8,
		Weight:         n.Weight,
		Confidence:     n.Confidence,
		Freshness:      n.Freshness,
	}
}

func mapNodeValidationErr(n ReplayNode, code string) error {
	switch code {
	case "invalid_node_id":
		return fmt.Errorf("%w: invalid node id %q", ErrInvalidGraph, n.ID)
	case "invalid_node_label":
		return fmt.Errorf("%w: invalid node label %q", ErrInvalidGraph, n.Label)
	case "invalid_weight":
		return fmt.Errorf("%w: node %q weight must be finite and >= 0", ErrInvalidGraph, n.ID)
	case "invalid_confidence":
		return fmt.Errorf("%w: node %q confidence must be finite in [0,1]", ErrInvalidGraph, n.ID)
	case "invalid_freshness":
		return fmt.Errorf("%w: node %q freshness must be finite in [0,1]", ErrInvalidGraph, n.ID)
	default:
		return fmt.Errorf("%w: node %q validation failed (%s)", ErrInvalidGraph, n.ID, code)
	}
}

// Validate checks that n has valid identifiers and finite bounded metrics.
func (n ReplayNode) Validate() error {
	out, err := runtimew5.TryValidateNode(nodeToValidationInput(n))
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidGraph, err)
	}
	if !out.Ok {
		return mapNodeValidationErr(n, out.Code)
	}
	return nil
}

// ReplayGraph is a portable, version-fenced state snapshot transferred between pods.
// SourcePod is transport metadata and is intentionally excluded from CanonicalDigest
// so clean cross-pod handoffs preserve identical canonical state digests.
type ReplayGraph struct {
	GraphVersion  int          `json:"graph_version"`
	SchemaVersion string       `json:"schema_version"`
	Epoch         int          `json:"epoch"`
	SourcePod     string       `json:"source_pod,omitempty"`
	Nodes         []ReplayNode `json:"nodes"`
	StateDigest   string       `json:"state_digest,omitempty"`
}

// canonicalGraphPayload excludes transport SourcePod and derived StateDigest.
type canonicalGraphPayload struct {
	GraphVersion  int          `json:"graph_version"`
	SchemaVersion string       `json:"schema_version"`
	Epoch         int          `json:"epoch"`
	Nodes         []ReplayNode `json:"nodes"`
}

// Clone returns a deep copy of g.
func (g ReplayGraph) Clone() ReplayGraph {
	cp := g
	cp.Nodes = slices.Clone(g.Nodes)
	return cp
}

// Validate checks all graph fields, node invariants, and StateDigest format.
func (g ReplayGraph) Validate() error {
	schemaTrim := strings.TrimSpace(g.SchemaVersion)
	schemaStr, schemaLong, schemaUTF8 := boundUTF8(schemaTrim, spec.MaxLabelLen)
	digestPresent := strings.TrimSpace(g.StateDigest) != ""
	var digestErr error
	digestValid := true
	if digestPresent {
		if _, err := model.NormalizeSHA256(g.StateDigest); err != nil {
			digestValid = false
			digestErr = err
		}
	}
	header := runtimew5.GraphHeaderInput{
		GraphVersion:       int64(g.GraphVersion),
		SchemaTrimmed:      schemaStr,
		SchemaTooLong:      schemaLong,
		SchemaValidUtf8:    schemaUTF8,
		Epoch:              int64(g.Epoch),
		NodeCount:          int64(len(g.Nodes)),
		StateDigestPresent: digestPresent,
		StateDigestValid:   digestValid,
	}

	if len(g.Nodes) <= 256 {
		nodesIn := make([]runtimew5.NodeValidationInput, len(g.Nodes))
		for i, node := range g.Nodes {
			nodesIn[i] = nodeToValidationInput(node)
		}
		res, err := runtimew5.TryValidateGraphBatch(runtimew5.GraphValidationInput{
			Header: header,
			Nodes:  nodesIn,
		})
		if err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidGraph, err)
		}
		if !res.Ok {
			return fmt.Errorf("%w: %s", ErrInvalidGraph, res.Err)
		}
		if res.Val.Ok {
			return nil
		}
		return mapGraphValidationErr(g, res.Val, digestErr)
	}

	// Pre-checked overflow path for >256 nodes: validate header, then each node via TryValidateNode.
	headerNoDigest := header
	headerNoDigest.StateDigestPresent = false
	hOut, err := runtimew5.TryValidateGraphHeader(headerNoDigest)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidGraph, err)
	}
	if !hOut.Ok {
		return mapGraphValidationErr(g, hOut, digestErr)
	}
	seen := make(map[string]struct{}, len(g.Nodes))
	for _, node := range g.Nodes {
		if err := node.Validate(); err != nil {
			return err
		}
		if _, dup := seen[node.ID]; dup {
			return fmt.Errorf("%w: duplicate node id %q", ErrInvalidGraph, node.ID)
		}
		seen[node.ID] = struct{}{}
	}
	hFinal, err := runtimew5.TryValidateGraphHeader(header)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidGraph, err)
	}
	if !hFinal.Ok {
		return mapGraphValidationErr(g, hFinal, digestErr)
	}
	return nil
}

func mapGraphValidationErr(g ReplayGraph, out runtimew5.ValidationOutcome, digestErr error) error {
	switch out.Code {
	case "invalid_graph_version":
		return fmt.Errorf("%w: graph_version must be >= 1, got %d", ErrInvalidGraph, g.GraphVersion)
	case "invalid_schema_version":
		return fmt.Errorf("%w: invalid schema_version %q", ErrInvalidGraph, g.SchemaVersion)
	case "invalid_epoch":
		return fmt.Errorf("%w: epoch must be >= 0, got %d", ErrInvalidGraph, g.Epoch)
	case "empty_nodes":
		return fmt.Errorf("%w: nodes must be non-empty", ErrInvalidGraph)
	case "duplicate_node_id":
		if out.BadIndex >= 0 && int(out.BadIndex) < len(g.Nodes) {
			return fmt.Errorf("%w: duplicate node id %q", ErrInvalidGraph, g.Nodes[out.BadIndex].ID)
		}
		return fmt.Errorf("%w: duplicate node id", ErrInvalidGraph)
	case "invalid_state_digest":
		return fmt.Errorf("%w: invalid state_digest: %v", ErrInvalidGraph, digestErr)
	default:
		if out.BadIndex >= 0 && int(out.BadIndex) < len(g.Nodes) {
			return mapNodeValidationErr(g.Nodes[out.BadIndex], out.Code)
		}
		return fmt.Errorf("%w: graph validation failed (%s)", ErrInvalidGraph, out.Code)
	}
}

// CanonicalDigest computes the deterministic SHA-256 digest of g excluding
// transport metadata (SourcePod) and derived StateDigest.
func (g ReplayGraph) CanonicalDigest() (string, error) {
	if err := g.Validate(); err != nil {
		return "", err
	}
	nodes := slices.Clone(g.Nodes)
	slices.SortFunc(nodes, func(a, b ReplayNode) int {
		return cmp.Compare(a.ID, b.ID)
	})
	payload := canonicalGraphPayload{
		GraphVersion:  g.GraphVersion,
		SchemaVersion: strings.TrimSpace(g.SchemaVersion),
		Epoch:         g.Epoch,
		Nodes:         nodes,
	}
	return spec.CanonicalDigest(payload)
}

// Seal validates g, sorts its nodes deterministically, and populates StateDigest.
func (g ReplayGraph) Seal() (ReplayGraph, error) {
	digest, err := g.CanonicalDigest()
	if err != nil {
		return ReplayGraph{}, err
	}
	out := g.Clone()
	out.SchemaVersion = strings.TrimSpace(out.SchemaVersion)
	slices.SortFunc(out.Nodes, func(a, b ReplayNode) int {
		return cmp.Compare(a.ID, b.ID)
	})
	out.StateDigest = digest
	return out, nil
}

// FenceCheck verifies that incoming satisfies schema, version, and canonical
// SHA-256 state digest fencing against the active federation expectations.
func FenceCheck(incoming ReplayGraph, expectedVersion int, expectedSchema string, expectedDigest string) error {
	if err := incoming.Validate(); err != nil {
		return err
	}
	wantSchemaTrim := strings.TrimSpace(expectedSchema)
	wantSchemaStr, wantSchemaLong, wantSchemaUTF8 := boundUTF8(wantSchemaTrim, spec.MaxLabelLen)
	inSchemaTrim := strings.TrimSpace(incoming.SchemaVersion)
	inSchemaStr, inSchemaLong, inSchemaUTF8 := boundUTF8(inSchemaTrim, spec.MaxLabelLen)

	computed, err := incoming.CanonicalDigest()
	if err != nil {
		return err
	}
	computedNorm, compErr := model.NormalizeSHA256(computed)
	compValid := compErr == nil && len(computedNorm) <= 80 && utf8.ValidString(computedNorm)
	if !compValid {
		computedNorm = ""
	}

	declaredPresent := strings.TrimSpace(incoming.StateDigest) != ""
	var declaredNorm string
	var declErr error
	declValid := true
	if declaredPresent {
		declaredNorm, declErr = model.NormalizeSHA256(incoming.StateDigest)
		declValid = declErr == nil && len(declaredNorm) <= 80 && utf8.ValidString(declaredNorm)
		if !declValid {
			declaredNorm = ""
		}
	}

	expectedPresent := strings.TrimSpace(expectedDigest) != ""
	var wantDigestNorm string
	var wantDigErr error
	wantDigValid := true
	if expectedPresent {
		wantDigestNorm, wantDigErr = model.NormalizeSHA256(expectedDigest)
		wantDigValid = wantDigErr == nil && len(wantDigestNorm) <= 80 && utf8.ValidString(wantDigestNorm)
		if !wantDigValid {
			wantDigestNorm = ""
		}
	}

	out, err := runtimew5.TryCheckFence(runtimew5.FenceCheckInput{
		ExpectedSchema:          wantSchemaStr,
		ExpectedSchemaTooLong:   wantSchemaLong,
		ExpectedSchemaValidUtf8: wantSchemaUTF8,
		IncomingSchema:          inSchemaStr,
		IncomingSchemaTooLong:   inSchemaLong,
		IncomingSchemaValidUtf8: inSchemaUTF8,
		IncomingGraphVersion:    int64(incoming.GraphVersion),
		ExpectedVersion:         int64(expectedVersion),
		ComputedDigest:          computedNorm,
		ComputedDigestValid:     compValid,
		DeclaredDigestPresent:   declaredPresent,
		DeclaredDigest:          declaredNorm,
		DeclaredDigestValid:     declValid,
		ExpectedDigestPresent:   expectedPresent,
		ExpectedDigest:          wantDigestNorm,
		ExpectedDigestValid:     wantDigValid,
	})
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidGraph, err)
	}
	if out.Ok {
		return nil
	}
	switch out.Code {
	case "invalid_expected_schema":
		return fmt.Errorf("%w: invalid expected schema %q", ErrInvalidGraph, expectedSchema)
	case "schema_mismatch":
		return fmt.Errorf("%w: got %q want %q", ErrVersionSkew, incoming.SchemaVersion, wantSchemaTrim)
	case "version_stale":
		return fmt.Errorf("%w: graph_version %d < expected %d", ErrStale, incoming.GraphVersion, expectedVersion)
	case "invalid_computed_digest":
		return fmt.Errorf("%w: %v", ErrInvalidGraph, compErr)
	case "invalid_declared_digest":
		return fmt.Errorf("%w: %v", ErrInvalidGraph, declErr)
	case "declared_digest_mismatch":
		return fmt.Errorf("%w: declared %s != computed %s", ErrDigestMismatch, declaredNorm, computedNorm)
	case "invalid_expected_digest":
		return fmt.Errorf("%w: invalid expected digest: %v", ErrInvalidGraph, wantDigErr)
	case "expected_digest_mismatch":
		return fmt.Errorf("%w: canonical digest %s != expected %s", ErrStale, computedNorm, wantDigestNorm)
	default:
		return fmt.Errorf("%w: fence check failed (%s)", ErrInvalidGraph, out.Code)
	}
}
