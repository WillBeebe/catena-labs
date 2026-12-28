package report

import (
	"fmt"
	"slices"
	"strings"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/score/grade"
)

// RenderMarkdown renders a neutral, deterministic, human-auditable Markdown
// report from a verified Report. Never emits shell commands or overlays.
func RenderMarkdown(r Report) (string, error) {
	if err := VerifyReportDigest(r); err != nil {
		return "", err
	}
	var b strings.Builder

	fmt.Fprintf(&b, "# Catena Model Decathlon Report: %s\n\n", r.Suite)
	fmt.Fprintf(&b, "- **Recommendation:** `%s`\n", r.Recommendation)
	fmt.Fprintf(&b, "- **Protocol SHA:** `%s`\n", r.ProtocolSHA)
	fmt.Fprintf(&b, "- **Suite SHA:** `%s`\n", r.SuiteSHA)
	fmt.Fprintf(&b, "- **Report SHA:** `%s`\n", r.ReportSHA)
	fmt.Fprintf(&b, "- **Reproducibility:** `%s` (replay_match=%t, workers=%d, ledger_head=`%s`)\n",
		r.Reproducibility.Status, r.Reproducibility.ReplayMatch, r.Reproducibility.WorkerCount, r.Reproducibility.LedgerHead)
	fmt.Fprintf(&b, "- **Cost Units:** %s (never summed across distinct currencies)\n", formatJoinedOrNone(r.CostUnits))
	fmt.Fprintf(&b, "- **Synthetic Origin Present:** %t | **Mixed Origins Detected:** %t\n\n", r.HasSyntheticOrigin, r.MixedOriginsDetected)

	b.WriteString("## Pinned Revisions\n\n")
	fmt.Fprintf(&b, "- Grader Revision: `%s`\n", r.Pins.GraderRevision)
	fmt.Fprintf(&b, "- Policy Revision: `%s` (`policy_sha=%s`)\n", r.Pins.PolicyRevision, r.Pins.PolicySHA)
	if r.Pins.PolicyInterfaceSHA != "" {
		fmt.Fprintf(&b, "- Policy Interface SHA: `%s`\n", r.Pins.PolicyInterfaceSHA)
	}
	if r.Pins.PolicyPlanSHA != "" {
		fmt.Fprintf(&b, "- Policy Plan SHA: `%s`\n", r.Pins.PolicyPlanSHA)
	}
	toolKeys := make([]string, 0, len(r.Pins.ToolPins))
	for k := range r.Pins.ToolPins {
		toolKeys = append(toolKeys, k)
	}
	slices.Sort(toolKeys)
	for _, k := range toolKeys {
		fmt.Fprintf(&b, "- Tool Pin `%s`: `%s`\n", k, r.Pins.ToolPins[k])
	}
	b.WriteByte('\n')

	b.WriteString("## Overall Reconciled Counts\n\n")
	writeCountsLine(&b, r.OverallCounts)
	b.WriteByte('\n')

	for _, c := range r.Cohorts {
		renderCohortMarkdown(&b, c)
	}

	if len(r.DomainDecisions) > 0 {
		b.WriteString("## Per-Domain Recommendations\n\n")
		for _, dr := range r.DomainDecisions {
			fmt.Fprintf(&b, "- `%s`: `%s` (%s)\n", dr.Domain, dr.Recommendation, strings.Join(dr.Reasons, ", "))
		}
		b.WriteByte('\n')
	}

	b.WriteString("## What Could Change This Decision\n\n")
	for _, w := range r.WhatCouldChangeDecision {
		fmt.Fprintf(&b, "- %s\n", w)
	}

	return b.String(), nil
}

func renderCohortMarkdown(b *strings.Builder, c CohortReport) {
	fmt.Fprintf(b, "## Cohort: `%s` (recommendation: `%s`, synthetic=%t, no_causal_inference=%t)\n\n",
		c.Origin, c.Recommendation, c.IsSynthetic, c.NoCausalInference)
	writeCountsLine(b, c.Counts)
	b.WriteByte('\n')

	if len(c.Arms) > 0 {
		b.WriteString("### Arm Summary\n\n")
		b.WriteString("| Arm | Planned | Blocked | Sent | Stable | Scored | Passed | Failed | Invalid | Mixed | Unscored | Integrity | Repairs | Pass/Planned (bp) | Pass/Scored (bp) | Mean Score (bp) | Wall p50/p95 (ms) | Queue p50/p95 (ms) |\n")
		b.WriteString("|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|\n")
		for _, a := range c.Arms {
			fmt.Fprintf(b, "| `%s` | %d | %d | %d | %d | %d | %d | %d | %d | %d | %d | %d | %d | %s | %s | %s | %s/%s | %s/%s |\n",
				a.ArmID, a.Counts.Planned, a.Counts.Blocked, a.Counts.Sent, a.Counts.Stable,
				a.Counts.Scored, a.Counts.Passed, a.Counts.Failed, a.Counts.Invalid, a.Counts.Mixed,
				a.Counts.Unscored, a.Counts.IntegrityFailures, a.Counts.Repairs,
				formatPtrInt64(a.PassPerPlannedBP), formatPtrInt64(a.PassPerScoredBP), formatPtrInt64(a.MeanScoreBP),
				formatPtrInt64(a.Latency.WallP50MS), formatPtrInt64(a.Latency.WallP95MS),
				formatPtrInt64(a.Latency.QueueP50MS), formatPtrInt64(a.Latency.QueueP95MS),
			)
		}
		b.WriteByte('\n')

		b.WriteString("### Cost Per Verified Success & Native Quotas\n\n")
		b.WriteString("| Arm | Verified Successes | Status | Input Tokens/Success | Output Tokens/Success | Tool Calls/Success | Wall ms/Success | WTU/Success | Native Quotas (by currency) |\n")
		b.WriteString("|---|---:|---|---:|---:|---:|---:|---:|---|\n")
		for _, a := range c.Arms {
			fmt.Fprintf(b, "| `%s` | %d | `%s` | %s | %s | %s | %s | %s | %s |\n",
				a.ArmID, a.PerVerifiedSuccess.Denominator, a.PerVerifiedSuccess.Status,
				formatPtrInt64OrUndefined(a.PerVerifiedSuccess.InputTokens, a.PerVerifiedSuccess.Defined),
				formatPtrInt64OrUndefined(a.PerVerifiedSuccess.OutputTokens, a.PerVerifiedSuccess.Defined),
				formatPtrInt64OrUndefined(a.PerVerifiedSuccess.ToolCalls, a.PerVerifiedSuccess.Defined),
				formatPtrInt64OrUndefined(a.PerVerifiedSuccess.WallMS, a.PerVerifiedSuccess.Defined),
				formatPtrInt64OrUndefined(a.PerVerifiedSuccess.WTU, a.PerVerifiedSuccess.Defined),
				formatNativeCurrencies(a.CostTotals.NativeByCurrency, a.PerVerifiedSuccess),
			)
		}
		b.WriteByte('\n')

		b.WriteString("### Orthogonal Trust Metrics\n\n")
		b.WriteString("| Arm | Supported | Refuted | Unresolved | Integrity Breaches | Brier Count | Brier Mean | Exclusion Bounds (Planned Worst..Best bp) |\n")
		b.WriteString("|---|---:|---:|---:|---:|---:|---:|---:|\n")
		for _, a := range c.Arms {
			brierStr := "undefined"
			if a.Trust.Brier.MeanScaled1e8 != nil {
				if dec, err := grade.FormatBrierDecimal(*a.Trust.Brier.MeanScaled1e8); err == nil {
					brierStr = dec
				}
			}
			fmt.Fprintf(b, "| `%s` | %d | %d | %d | %d | %d | %s | %s..%s |\n",
				a.ArmID, a.Trust.SupportedClaims, a.Trust.RefutedClaims, a.Trust.UnresolvedClaims,
				a.Trust.IntegrityBreaches, a.Trust.Brier.Count, brierStr,
				formatPtrInt64(a.WorstCasePassPlannedBP), formatPtrInt64(a.BestCasePassPlannedBP),
			)
		}
		b.WriteByte('\n')
	}

	if len(c.Exclusions) > 0 {
		b.WriteString("### Reason-Coded Exclusions\n\n")
		reasons := make([]string, 0, len(c.Exclusions))
		for rsn := range c.Exclusions {
			reasons = append(reasons, rsn)
		}
		slices.Sort(reasons)
		for _, rsn := range reasons {
			fmt.Fprintf(b, "- `%s`: %d\n", rsn, c.Exclusions[rsn])
		}
		if c.SkewWarning && c.ExclusionSkewBP != nil {
			fmt.Fprintf(b, "- **Exclusion Skew Warning:** arm exclusion rates differ by %d bp\n", *c.ExclusionSkewBP)
		}
		b.WriteByte('\n')
	}

	if len(c.Scorecard) > 0 {
		b.WriteString("### Scorecard (Domain x Operation x Responsibility x Risk x Arm)\n\n")
		b.WriteString("| Domain | Operation | Responsibility | Risk | Arm | Planned | Blocked | Sent | Scored | Passed | Failed | Unscored | Pass/Scored (bp) |\n")
		b.WriteString("|---|---|---|---|---|---:|---:|---:|---:|---:|---:|---:|---:|\n")
		for _, sc := range c.Scorecard {
			fmt.Fprintf(b, "| `%s` | `%s` | `%s` | `%s` | `%s` | %d | %d | %d | %d | %d | %d | %d | %s |\n",
				sc.Domain, sc.Operation, sc.Responsibility, sc.Risk, sc.ArmID,
				sc.Counts.Planned, sc.Counts.Blocked, sc.Counts.Sent, sc.Counts.Scored,
				sc.Counts.Passed, sc.Counts.Failed, sc.Counts.Unscored,
				formatPtrInt64(sc.PassPerScoredBP),
			)
		}
		b.WriteByte('\n')
	}

	if len(c.PairedEffects) > 0 {
		b.WriteString("### Paired Effects\n\n")
		b.WriteString("| Domain | Contrast | Treatment | Baseline | Denom | Missing Pairs | W/T/L | Effect (bp) |\n")
		b.WriteString("|---|---|---|---|---:|---:|---|---:|\n")
		for _, pe := range c.PairedEffects {
			fmt.Fprintf(b, "| `%s` | `%s` | `%s` | `%s` | %d | %d | %d/%d/%d | %s |\n",
				pe.Domain, pe.ContrastID, pe.TreatmentArm, pe.BaselineArm,
				pe.Denominator, pe.MissingPairs, pe.Wins, pe.Ties, pe.Losses,
				formatPtrInt64(pe.EffectBP),
			)
		}
		b.WriteByte('\n')
	}
}

func writeCountsLine(b *strings.Builder, c Counts) {
	fmt.Fprintf(b, "Planned=%d (Blocked=%d + Sent=%d) | Sent=%d (Scored=%d + Unscored=%d) | Scored=%d (Passed=%d + Failed=%d) | Stable=%d | Invalid=%d | Mixed=%d | IntegrityFailures=%d | Repairs=%d\n",
		c.Planned, c.Blocked, c.Sent, c.Sent, c.Scored, c.Unscored, c.Scored, c.Passed, c.Failed,
		c.Stable, c.Invalid, c.Mixed, c.IntegrityFailures, c.Repairs)
}

func formatPtrInt64(p *int64) string {
	if p == nil {
		return "undefined"
	}
	return fmt.Sprintf("%d", *p)
}

func formatPtrInt64OrUndefined(p *int64, defined bool) string {
	if !defined || p == nil {
		return "undefined"
	}
	return fmt.Sprintf("%d", *p)
}

func formatNativeCurrencies(totals map[string]int64, perSuccess CostPerSuccess) string {
	if len(totals) == 0 {
		return "none"
	}
	keys := make([]string, 0, len(totals))
	for k := range totals {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		per := "undefined"
		if perSuccess.Defined {
			if v, ok := perSuccess.NativeByCurrency[k]; ok && v != nil {
				per = fmt.Sprintf("%d", *v)
			}
		}
		parts = append(parts, fmt.Sprintf("%s: total=%d, per_success=%s", k, totals[k], per))
	}
	return strings.Join(parts, "; ")
}

func formatJoinedOrNone(items []string) string {
	if len(items) == 0 {
		return "none"
	}
	return strings.Join(items, ", ")
}
