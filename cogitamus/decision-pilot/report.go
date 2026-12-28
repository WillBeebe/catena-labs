package main

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"slices"
	"strconv"
	"strings"
)

type judgment struct {
	choice                                 string
	right                                  int
	latency, charged, written, prob, brier float64
}
type ledger map[string]map[string]judgment

func number(s string) float64 {
	x := must(strconv.ParseFloat(s, 64))
	if math.IsNaN(x) || math.IsInf(x, 0) || x < 0 {
		panic("invalid numeric value")
	}
	return x
}
func (l ledger) load(file string, models []string, cases []item) {
	f := must(os.Open(file + ".csv"))
	defer f.Close()
	rows := must(csv.NewReader(f).ReadAll())
	if len(rows) != 1+len(cases)*len(models) {
		panic("incomplete file " + file)
	}
	for _, name := range models {
		l[name] = make(map[string]judgment)
	}
	for i, row := range rows[1:] {
		c := cases[i/len(models)]
		name := models[i%len(models)]
		if row[0] != c.id || row[1] != c.group || row[2] != name || row[4] != c.key || c.q.Criteria[row[3]] == "" {
			panic("unmatched case " + c.id)
		}
		v := judgment{choice: row[3], latency: number(row[8]) / 1000}
		if row[3] == c.key {
			v.right = 1
		}
		if strconv.Itoa(v.right) != row[5] {
			panic("incorrect score " + c.id)
		}
		if file != "history" {
			v.charged = number(row[10])
			v.written = number(row[11])
			v.prob = number(row[6])
			v.brier = number(row[7])
			var d map[string]float64
			if err := json.Unmarshal([]byte(row[9]), &d); err != nil {
				panic(err)
			}
			a := must(validateChoice(answer{Choice: row[3], Probabilities: d}, c))
			gap := v.prob - float64(v.right)
			if v.prob != a.Probabilities[a.Choice] || math.Abs(v.brier-gap*gap) > 1e-9 {
				panic("invalid confidence " + c.id)
			}
		}
		l[name][c.id] = v
	}
}

// The six histories for a seed share random draws. Keep them together.
func pairedAccuracy(x, y map[string]judgment, cases []item) (float64, float64, float64) {
	var totals [64]int
	var sum int
	for _, c := range cases {
		i := must(strconv.Atoi(c.id[1:4]))
		diff := x[c.id].right - y[c.id].right
		totals[i] += diff
		sum += diff
	}
	r := rand.New(rand.NewPCG(762, 91))
	var samples [10000]int
	for i := range samples {
		for range totals {
			samples[i] += totals[r.IntN(len(totals))]
		}
	}
	slices.Sort(samples[:])
	k := 100 / float64(len(cases))
	return float64(sum) * k, float64(samples[250]) * k, float64(samples[9749]) * k
}

func report() {
	fmt.Println("suite,model,correct,n,accuracy_pct,mean_top_probability,top_brier,median_ms,p95_ms,cost_usd,written_off_usd,vs_gemini_pp,gemini_lo95,gemini_hi95,vs_jev_pp,jev_lo95,jev_hi95,former_best_choices,switched_cases")
	for _, suite := range []string{"history", "tickets"} {
		l := ledger{}
		var names []string
		var cases []item
		groups := []string{"tickets"}
		if suite == "history" {
			cases = histories()
			groups = []string{"all", "stable", "switch", "low_stable", "low_switch", "center_stable", "center_switch", "high_stable", "high_switch"}
			names = []string{"Base", "Adapt", "lifetime", "four", "GRU_109", "GRU_263", "GRU_587"}
			l.load("history", names, cases)
		} else {
			cases = tickets()
		}
		for _, p := range []string{"gemini", "jev"} {
			name := services[p].model
			names = append(names, name)
			l.load(p+"-"+suite, []string{name}, cases)
		}
		labels := make(map[string]string)
		for _, c := range cases {
			labels[c.id] = c.key
		}
		for _, group := range groups {
			var selected []item
			for _, c := range cases {
				if group == "all" || group == c.group || strings.HasSuffix(c.group, "_"+group) {
					selected = append(selected, c)
				}
			}
			for _, model := range names {
				var a judgment
				old, changed := 0, 0
				var ms []float64
				for _, c := range selected {
					v := l[model][c.id]
					if strings.HasSuffix(c.group, "_switch") {
						changed++
						if v.choice == labels[strings.TrimSuffix(c.id, "_switch")+"_stable"] {
							old++
						}
					}
					a.right += v.right
					a.prob += v.prob
					a.brier += v.brier
					a.charged += v.charged
					a.written += v.written
					ms = append(ms, v.latency)
				}
				slices.Sort(ms)
				n := float64(len(selected))
				fmt.Printf("%s,%s,%d,%d,%.3f,", group, model, a.right, len(selected), 100*float64(a.right)/n)
				if model == services["gemini"].model || model == services["jev"].model {
					fmt.Printf("%.5f,%.5f", a.prob/n, a.brier/n)
				} else {
					fmt.Print(",")
				}
				fmt.Printf(",%.4f,%.4f,%.6f,%.6f", (ms[(len(ms)-1)/2]+ms[len(ms)/2])/2, ms[int(math.Ceil(n*.95))-1], a.charged, a.written)
				if suite == "history" {
					for _, p := range []string{"gemini", "jev"} {
						d, lo, hi := pairedAccuracy(l[model], l[services[p].model], selected)
						fmt.Printf(",%.3f,%.3f,%.3f", d, lo, hi)
					}
				} else {
					fmt.Print(",,,,,,")
				}
				if changed > 0 {
					fmt.Printf(",%d,%d", old, changed)
				} else {
					fmt.Print(",,")
				}
				fmt.Println()
			}
		}
	}
}
