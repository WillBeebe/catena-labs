package uxpanel

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// LeakFinding records one detected label/identity leak in a panelist-visible view.
type LeakFinding struct {
	PresentationID string `json:"presentation_id"`
	Field          string `json:"field"`
	Category       string `json:"category"` // label | marker | digest | identifier | canary | upload_uri
	Detail         string `json:"detail"`
}

var forbiddenLeakMarkers = []string{
	"treatment",
	"baseline",
	"control_arm",
	"arm_id",
	"model_id",
	"model_name",
	"model_hint",
	"provider",
	"winner",
	"loser",
	"oracle",
	"gold",
	"mutant",
	"grader",
	"is_mirror",
	"mirror_of",
	"reversed",
	"swapped",
	"position_check",
	"pair_key",
	"family_id",
	"case_id",
	"slot_id",
	"panel_id",
	"blinding_key",
	"expected_outcome",
	"authoring_id",
	"canary",
	"private_tag",
	"solution_path",
	"/usr/",
	"/home/",
	"/tmp/",
}

var forbiddenURIPrefixes = []string{
	"http://",
	"https://",
	"ftp://",
	"ftps://",
	"gs://",
	"s3://",
	"file://",
	"data:",
	"upload:",
	"upload://",
	"ws://",
	"wss://",
}

func checkNoUploadURI(ref string) error {
	if len(ref) == 0 || len(ref) > 256 {
		return fmt.Errorf("reference length %d out of range [1,256]", len(ref))
	}
	if strings.Contains(ref, "..") {
		return fmt.Errorf("%w: reference must not contain path traversal", ErrUploadForbidden)
	}
	for i := 0; i < len(ref); i++ {
		c := ref[i]
		if c <= 0x20 || c >= 0x7f {
			return fmt.Errorf("%w: reference contains forbidden whitespace or control byte 0x%02x", ErrUploadForbidden, c)
		}
		switch c {
		case ';', '|', '&', '$', '`', '<', '>', '\'', '"', '\\':
			return fmt.Errorf("%w: reference contains forbidden shell metacharacter %q", ErrUploadForbidden, c)
		}
	}
	lower := strings.ToLower(ref)
	for _, pfx := range forbiddenURIPrefixes {
		if strings.HasPrefix(lower, pfx) || strings.Contains(lower, pfx) {
			return fmt.Errorf("%w: forbidden URI scheme %q", ErrUploadForbidden, pfx)
		}
	}
	return nil
}

// DetectLeakage scans every panelist-visible field of pres against the private
// PairSpec identifiers, digests, explicit canaries, and forbidden markers.
// It never leaks secret canary values in LeakFinding.Detail.
func DetectLeakage(pres BlindedPresentation, pair PairSpec, relatedPresentationIDs []string) []LeakFinding {
	findings := make([]LeakFinding, 0)

	if pres.SideA.Label != LabelSlotA {
		findings = append(findings, LeakFinding{
			PresentationID: pres.PresentationID,
			Field:          "side_a.label",
			Category:       "label",
			Detail:         fmt.Sprintf("side_a.label %q must be %q", pres.SideA.Label, LabelSlotA),
		})
	}
	if pres.SideB.Label != LabelSlotB {
		findings = append(findings, LeakFinding{
			PresentationID: pres.PresentationID,
			Field:          "side_b.label",
			Category:       "label",
			Detail:         fmt.Sprintf("side_b.label %q must be %q", pres.SideB.Label, LabelSlotB),
		})
	}

	digests := []string{
		strings.ToLower(pair.ProtocolSHA),
		strings.ToLower(pair.PairKey),
		strings.ToLower(pair.SlotIDTreatment),
		strings.ToLower(pair.SlotIDBaseline),
	}
	tokens := []string{
		pair.TreatmentArm,
		pair.BaselineArm,
		pair.CaseID,
		pair.FamilyID,
	}
	for _, rid := range relatedPresentationIDs {
		if rid != "" && rid != pres.PresentationID {
			tokens = append(tokens, rid)
		}
	}
	canaries := make([]string, 0, len(pair.ExtraCanaries))
	for _, c := range pair.ExtraCanaries {
		lc := strings.ToLower(strings.TrimSpace(c))
		if lc != "" {
			canaries = append(canaries, lc)
		}
	}

	scan := func(field, text string) {
		if text == "" {
			return
		}
		lower := strings.ToLower(text)
		for _, pfx := range forbiddenURIPrefixes {
			if strings.Contains(lower, pfx) {
				findings = append(findings, LeakFinding{
					PresentationID: pres.PresentationID,
					Field:          field,
					Category:       "upload_uri",
					Detail:         fmt.Sprintf("contains forbidden URI scheme %q", pfx),
				})
			}
		}
		for _, c := range canaries {
			if (len(c) >= 6 && strings.Contains(lower, c)) || containsTokenFold(lower, c) {
				findings = append(findings, LeakFinding{
					PresentationID: pres.PresentationID,
					Field:          field,
					Category:       "canary",
					Detail:         "exposes private canary token",
				})
			}
		}
		for _, d := range digests {
			if len(d) == 64 && strings.Contains(lower, d) {
				findings = append(findings, LeakFinding{
					PresentationID: pres.PresentationID,
					Field:          field,
					Category:       "digest",
					Detail:         "exposes private SHA-256 digest",
				})
			}
		}
		for _, tok := range tokens {
			lt := strings.ToLower(strings.TrimSpace(tok))
			if lt != "" && containsTokenFold(lower, lt) {
				findings = append(findings, LeakFinding{
					PresentationID: pres.PresentationID,
					Field:          field,
					Category:       "identifier",
					Detail:         "exposes private arm/case/pair/presentation identifier",
				})
			}
		}
		for _, marker := range forbiddenLeakMarkers {
			if strings.Contains(lower, marker) {
				findings = append(findings, LeakFinding{
					PresentationID: pres.PresentationID,
					Field:          field,
					Category:       "marker",
					Detail:         fmt.Sprintf("contains forbidden marker %q", marker),
				})
			}
		}
	}

	scan("presentation_id", pres.PresentationID)
	scan("prompt", pres.Prompt)
	scan("notes", pres.Notes)

	scanSide := func(prefix string, side SideBundle) {
		scan(prefix+".artifact_key", side.ArtifactKey)
		for i, cap := range side.Captures {
			cp := fmt.Sprintf("%s.captures[%d]", prefix, i)
			scan(cp+".capture_ref", cap.CaptureRef)
			keys := make([]string, 0, len(cap.Metadata))
			for k := range cap.Metadata {
				keys = append(keys, k)
			}
			slices.Sort(keys)
			for _, k := range keys {
				scan(cp+".metadata_key."+k, k)
				scan(cp+".metadata."+k, cap.Metadata[k])
			}
		}
	}
	scanSide("side_a", pres.SideA)
	scanSide("side_b", pres.SideB)

	return findings
}

// ValidateBlindedPresentation validates schema, surfaces, and zero leakage.
func ValidateBlindedPresentation(pres BlindedPresentation, pair PairSpec, relatedPresentationIDs []string) error {
	if err := pres.Validate(); err != nil {
		return err
	}
	findings := DetectLeakage(pres, pair, relatedPresentationIDs)
	if len(findings) > 0 {
		first := findings[0]
		return fmt.Errorf("%w: presentation %q field %s (%s): %s",
			ErrLabelLeakage, first.PresentationID, first.Field, first.Category, first.Detail)
	}
	return nil
}

func containsTokenFold(haystack, needle string) bool {
	if needle == "" || len(needle) > len(haystack) {
		return false
	}
	offset := 0
	for {
		idx := strings.Index(haystack[offset:], needle)
		if idx < 0 {
			return false
		}
		pos := offset + idx
		end := pos + len(needle)
		leftOK := pos == 0
		if !leftOK {
			r, _ := utf8.DecodeLastRuneInString(haystack[:pos])
			leftOK = !isAlphaNumRune(r)
		}
		rightOK := end == len(haystack)
		if !rightOK {
			r, _ := utf8.DecodeRuneInString(haystack[end:])
			rightOK = !isAlphaNumRune(r)
		}
		if leftOK && rightOK {
			return true
		}
		offset = pos + 1
	}
}

func isAlphaNumRune(r rune) bool {
	if r < utf8.RuneSelf {
		return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
	}
	return unicode.IsLetter(r) || unicode.IsDigit(r)
}
