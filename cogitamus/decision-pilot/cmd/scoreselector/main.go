// Command scoreselector recomputes paired selector metrics from the compressed
// per-world predictions in a decision-pilot run directory.
package main

import (
	"compress/gzip"
	"encoding/csv"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
)

type panelSpec struct {
	label string
	seed  int64
	count int
}

type table struct {
	cols map[string]int
	rows [][]string
}

func readGzipCSV(path string) table {
	f, err := os.Open(path)
	if err != nil {
		panic(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		panic(err)
	}
	defer gz.Close()
	return readCSV(gz)
}

func readPlainCSV(path string) table {
	f, err := os.Open(path)
	if err != nil {
		panic(err)
	}
	defer f.Close()
	return readCSV(f)
}

func readCSV(r io.Reader) table {
	cr := csv.NewReader(r)
	header, err := cr.Read()
	if err != nil {
		panic(err)
	}
	cols := make(map[string]int, len(header))
	for i, name := range header {
		cols[name] = i
	}
	var rows [][]string
	for {
		rec, err := cr.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			panic(err)
		}
		rows = append(rows, rec)
	}
	return table{cols: cols, rows: rows}
}

func mustInt(s string) int64 {
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		panic(err)
	}
	return v
}

func mustAssert(cond bool, msg string) {
	if !cond {
		panic("assertion failed: " + msg)
	}
}

type panelBlock struct {
	label    string
	count    int
	policies []string
	cols     map[string]int
	rows     [][]string // flattened [world][rate(3)][shift(2)][policy(P)]
}

func (b *panelBlock) at(w, r, s, p int) []string {
	np := len(b.policies)
	return b.rows[(((w*3)+r)*2+s)*np+p]
}

func (b *panelBlock) getStr(w, r, s, p int, col string) string {
	return b.at(w, r, s, p)[b.cols[col]]
}

func (b *panelBlock) getInt(w, r, s, p int, col string) int64 {
	return mustInt(b.getStr(w, r, s, p, col))
}

func load(root, name string, panels []panelSpec, policies []string) []panelBlock {
	t := readGzipCSV(filepath.Join(root, name+".csv.gz"))
	rates := []string{"low", "center", "high"}
	var out []panelBlock
	start := 0
	for _, spec := range panels {
		end := start + spec.count*6*len(policies)
		mustAssert(end <= len(t.rows), "short data for "+spec.label)
		b := panelBlock{
			label:    spec.label,
			count:    spec.count,
			policies: policies,
			cols:     t.cols,
			rows:     t.rows[start:end],
		}
		for w := 0; w < spec.count; w++ {
			wantSeed := spec.seed + int64(w)
			wantRef := b.getInt(w, 0, 0, 0, "ref")
			for r := 0; r < 3; r++ {
				for s := 0; s < 2; s++ {
					for p, pol := range policies {
						mustAssert(b.getStr(w, r, s, p, "panel") == spec.label, "panel")
						mustAssert(b.getInt(w, r, s, p, "seed") == wantSeed, "seed")
						mustAssert(b.getStr(w, r, s, p, "rate") == rates[r], "rate")
						mustAssert(b.getInt(w, r, s, p, "shift") == int64(s), "shift")
						mustAssert(b.getInt(w, r, s, p, "ref") == wantRef, "ref")
						if name != "short" {
							mustAssert(b.getStr(w, r, s, p, "policy") == pol, "policy")
							if s == 1 {
								mustAssert(b.getInt(w, r, 0, p, "old_before") == b.getInt(w, r, 1, p, "old_before"), "old_before")
							}
							mustAssert(b.getInt(w, r, s, p, "base_picks") <= b.getInt(w, r, s, p, "disagree"), "base_picks<=disagree")
							mustAssert(b.getInt(w, r, s, p, "early_misses") <= b.getInt(w, r, s, p, "after_misses"), "early<=after")
							mustAssert(b.getInt(w, r, s, p, "after_misses") <= b.getInt(w, r, s, p, "misses"), "after<=misses")
							if s == 0 {
								mustAssert(b.getInt(w, r, 0, p, "old_after")+b.getInt(w, r, 0, p, "early_misses") == 100, "old_after+early_misses==100")
							}
						} else {
							first := b.getInt(w, r, s, p, "first")
							best := b.getInt(w, r, s, p, "best")
							mustAssert((first != best) == (s != 0), "shift==first!=best")
							baseV := b.getInt(w, r, s, p, "Base")
							adaptV := b.getInt(w, r, s, p, "Adapt")
							for _, gate := range []string{"Short", "Coin", "Recent"} {
								g := b.getInt(w, r, s, p, gate)
								mustAssert(g == baseV || g == adaptV, "gate in {Base,Adapt}")
							}
						}
					}
				}
			}
		}
		out = append(out, b)
		start = end
	}
	mustAssert(start == len(t.rows), "unused rows")
	return out
}

func bridge(root string, b *panelBlock) map[string][][3][2]int64 {
	var ids []string
	var bests []int64
	rates := []string{"low", "center", "high"}
	for w := 0; w < b.count; w++ {
		for r := 0; r < 3; r++ {
			for s := 0; s < 2; s++ {
				seed := b.getInt(w, r, s, 0, "seed")
				reg := "stable"
				if s != 0 {
					reg = "switch"
				}
				ids = append(ids, fmt.Sprintf("h%03d-%s_%s", seed-4000000, rates[r], reg))
				bests = append(bests, b.getInt(w, r, s, 0, "best"))
			}
		}
	}
	preds := make(map[string][][3][2]int64, 2)
	for _, name := range []string{"gemini", "jev"} {
		t := readPlainCSV(filepath.Join(filepath.Dir(root), "2026-12-27", name+"-history.csv"))
		mustAssert(len(t.rows) == len(ids), "bridge row count")
		arr := make([][3][2]int64, b.count)
		idx := 0
		for w := 0; w < b.count; w++ {
			for r := 0; r < 3; r++ {
				for s := 0; s < 2; s++ {
					row := t.rows[idx]
					mustAssert(row[t.cols["id"]] == ids[idx], "bridge id")
					mustAssert(mustInt(row[t.cols["label"]]) == bests[idx], "bridge label")
					arr[w][r][s] = mustInt(row[t.cols["choice"]])
					idx++
				}
			}
		}
		preds[name] = arr
	}
	return preds
}

func worldMeans(vals [][]float64) []float64 {
	out := make([]float64, len(vals))
	for i, row := range vals {
		var sum float64
		for _, v := range row {
			sum += v
		}
		out[i] = sum / float64(len(row))
	}
	return out
}

func pairwiseSum(xs []float64) float64 {
	if len(xs) <= 128 {
		var r [8]float64
		i := 0
		for ; i+8 <= len(xs); i += 8 {
			r[0] += xs[i]
			r[1] += xs[i+1]
			r[2] += xs[i+2]
			r[3] += xs[i+3]
			r[4] += xs[i+4]
			r[5] += xs[i+5]
			r[6] += xs[i+6]
			r[7] += xs[i+7]
		}
		sum := ((r[0] + r[1]) + (r[2] + r[3])) + ((r[4] + r[5]) + (r[6] + r[7]))
		for ; i < len(xs); i++ {
			sum += xs[i]
		}
		return sum
	}
	mid := len(xs) / 2
	return pairwiseSum(xs[:mid]) + pairwiseSum(xs[mid:])
}

func meanSlice(xs []float64) float64 {
	return pairwiseSum(xs) / float64(len(xs))
}

func interval(diff [][]float64) (mean, low, high float64) {
	x := worldMeans(diff)
	m := meanSlice(x)
	sq := make([]float64, len(x))
	for i, v := range x {
		d := v - m
		sq[i] = d * d
	}
	sd := math.Sqrt(pairwiseSum(sq) / float64(len(x)-1))
	h := 1.96 * sd / math.Sqrt(float64(len(x)))
	return m, m - h, m + h
}

func fmtFloat(v float64) string {
	return strconv.FormatFloat(v, 'f', 5, 64)
}

func fmtRatio(num, den float64) string {
	if den == 0 {
		return ""
	}
	return fmtFloat(100 * num / den)
}

type routeInfo struct {
	disagree string
	basePct  string
}

func report(root string, out io.Writer) {
	cw := csv.NewWriter(out)
	_ = cw.Write([]string{
		"panel", "rate", "regime", "worlds", "cases", "policy", "metric", "mean",
		"selector", "selector_minus_policy", "low95", "high95", "disagree_pct",
		"base_pct_of_disagreements",
	})

	online := []string{"Base", "Adapt", "Long", "Short", "Recent", "Coin", "four", "lifetime"}
	repeatPolicies := append(append([]string(nil), online...), "Blind10")
	shortPanels := []panelSpec{
		{"fixed", 40000000, 8192},
		{"variable", 41000000, 8192},
		{"bridge", 4000000, 64},
	}

	type kindSpec struct {
		name     string
		panels   []panelSpec
		policies []string
	}
	kinds := []kindSpec{
		{"short", shortPanels, []string{""}},
		{"online", []panelSpec{{"online", 42000000, 2048}}, online},
		{"repeat", []panelSpec{{"repeat", 43000000, 2048}}, repeatPolicies},
	}

	rateNames := []string{"low", "center", "high", "all"}
	regimeNames := []string{"stable", "switch", "both"}

	for _, kind := range kinds {
		blocks := load(root, kind.name, kind.panels, kind.policies)
		for bi := range blocks {
			b := &blocks[bi]
			var ada map[string][][3][2]int64
			if b.label == "bridge" {
				ada = bridge(root, b)
			}
			for ir, rate := range rateNames {
				rLo, rHi := ir, ir+1
				if rate == "all" {
					rLo, rHi = 0, 3
				}
				for k, regime := range regimeNames {
					sLo, sHi := k, k+1
					if regime == "both" {
						sLo, sHi = 0, 2
					}
					perWorld := (rHi - rLo) * (sHi - sLo)
					cases := b.count * perWorld

					emit := func(metric, selector string, order []string, scores map[string][][]float64, routing map[string]routeInfo) {
						sel := scores[selector]
						for _, model := range order {
							sc := scores[model]
							diff := make([][]float64, b.count)
							flat := make([]float64, 0, cases)
							for w := 0; w < b.count; w++ {
								diff[w] = make([]float64, perWorld)
								for j := 0; j < perWorld; j++ {
									flat = append(flat, sc[w][j])
									diff[w][j] = sel[w][j] - sc[w][j]
								}
							}
							mMean := meanSlice(flat)
							dMean, low, high := interval(diff)
							rt := routing[model]
							_ = cw.Write([]string{
								b.label, rate, regime,
								strconv.Itoa(b.count), strconv.Itoa(cases),
								model, metric, fmtFloat(mMean),
								selector, fmtFloat(dMean), fmtFloat(low), fmtFloat(high),
								rt.disagree, rt.basePct,
							})
						}
					}

					if kind.name == "short" {
						models := []string{"Base", "Adapt", "Short", "Recent", "Coin", "four", "lifetime"}
						acc := make(map[string][][]float64, len(models)+3)
						for _, m := range models {
							arr := make([][]float64, b.count)
							for w := 0; w < b.count; w++ {
								arr[w] = make([]float64, 0, perWorld)
								for r := rLo; r < rHi; r++ {
									for s := sLo; s < sHi; s++ {
										v := 0.0
										if b.getInt(w, r, s, 0, m) == b.getInt(w, r, s, 0, "best") {
											v = 100.0
										}
										arr[w] = append(arr[w], v)
									}
								}
							}
							acc[m] = arr
						}
						order := append([]string(nil), models...)
						if b.label == "bridge" && rate == "all" && regime == "both" {
							for _, m := range []string{"gemini", "jev"} {
								preds := ada[m]
								arr := make([][]float64, b.count)
								for w := 0; w < b.count; w++ {
									arr[w] = make([]float64, 0, perWorld)
									for r := rLo; r < rHi; r++ {
										for s := sLo; s < sHi; s++ {
											v := 0.0
											if preds[w][r][s] == b.getInt(w, r, s, 0, "best") {
												v = 100.0
											}
											arr[w] = append(arr[w], v)
										}
									}
								}
								acc[m] = arr
								order = append(order, m)
							}
						}
						ceil := make([][]float64, b.count)
						for w := 0; w < b.count; w++ {
							ceil[w] = make([]float64, perWorld)
							for j := 0; j < perWorld; j++ {
								ceil[w][j] = math.Max(acc["Base"][w][j], acc["Adapt"][w][j])
							}
						}
						acc["ceiling"] = ceil
						order = append(order, "ceiling")

						routing := make(map[string]routeInfo, 3)
						var diffSum float64
						baseMatch := make(map[string]float64, 3)
						for w := 0; w < b.count; w++ {
							for r := rLo; r < rHi; r++ {
								for s := sLo; s < sHi; s++ {
									bv := b.getInt(w, r, s, 0, "Base")
									av := b.getInt(w, r, s, 0, "Adapt")
									if bv != av {
										diffSum++
										for _, m := range []string{"Short", "Recent", "Coin"} {
											if b.getInt(w, r, s, 0, m) == bv {
												baseMatch[m]++
											}
										}
									}
								}
							}
						}
						disagreePct := fmtFloat(100.0 * diffSum / float64(cases))
						for _, m := range []string{"Short", "Recent", "Coin"} {
							routing[m] = routeInfo{disagree: disagreePct, basePct: fmtRatio(baseMatch[m], diffSum)}
						}
						emit("accuracy_pct", "Short", order, acc, routing)

						if regime != "both" {
							firstSrc := make(map[string][][]float64, len(models))
							for _, m := range models {
								arr := make([][]float64, b.count)
								for w := 0; w < b.count; w++ {
									arr[w] = make([]float64, 0, perWorld)
									for r := rLo; r < rHi; r++ {
										for s := sLo; s < sHi; s++ {
											v := 0.0
											if b.getInt(w, r, s, 0, m) == b.getInt(w, r, s, 0, "first") {
												v = 100.0
											}
											arr[w] = append(arr[w], v)
										}
									}
								}
								firstSrc[m] = arr
							}
							emit("first_source_pct", "Short", models, firstSrc, nil)
						}
					} else {
						routing := make(map[string]routeInfo)
						for pi, m := range kind.policies {
							switch m {
							case "Long", "Short", "Recent", "Coin", "Blind10":
								var disSum, baseSum float64
								for w := 0; w < b.count; w++ {
									for r := rLo; r < rHi; r++ {
										for s := sLo; s < sHi; s++ {
											disSum += float64(b.getInt(w, r, s, pi, "disagree"))
											baseSum += float64(b.getInt(w, r, s, pi, "base_picks"))
										}
									}
								}
								routing[m] = routeInfo{
									disagree: fmtFloat((disSum / float64(cases)) / 10.0),
									basePct:  fmtRatio(baseSum, disSum),
								}
							}
						}
						metrics := []struct {
							col   string
							name  string
							scale float64
						}{
							{"misses", "regret", 0.2},
							{"hits", "successes", 1.0},
							{"early_misses", "first100_regret", 0.2},
							{"after_misses", "post_regret", 0.2},
							{"old_before", "first_source_pre_pct", 1.0},
							{"old_after", "first_source_post_pct", 1.0},
						}
						selector := "Long"
						if kind.name == "repeat" {
							selector = "Recent"
						}
						for _, mt := range metrics {
							scores := make(map[string][][]float64, len(kind.policies))
							for pi, m := range kind.policies {
								arr := make([][]float64, b.count)
								for w := 0; w < b.count; w++ {
									arr[w] = make([]float64, 0, perWorld)
									for r := rLo; r < rHi; r++ {
										for s := sLo; s < sHi; s++ {
											arr[w] = append(arr[w], float64(b.getInt(w, r, s, pi, mt.col))*mt.scale)
										}
									}
								}
								scores[m] = arr
							}
							var rt map[string]routeInfo
							if mt.col == "misses" {
								rt = routing
							}
							emit(mt.name, selector, kind.policies, scores, rt)
						}
					}
				}
			}
		}
	}
	cw.Flush()
	if err := cw.Error(); err != nil {
		panic(err)
	}
}

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintf(os.Stderr, "usage: scoreselector <run-dir>\n")
		os.Exit(2)
	}
	report(os.Args[1], os.Stdout)
}
