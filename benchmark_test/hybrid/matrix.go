package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"time"
)

func main() {
	matrix := flag.Bool("matrix", false, "run the synthetic comparison")
	dir := flag.String("out", "", "new results directory")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	var err error
	switch {
	case *matrix && *dir != "":
		err = run(ctx, *dir)
	case flag.NArg() == 4 && flag.Arg(0) == "worker":
		err = worker(ctx)
	default:
		flag.Usage()
		os.Exit(2)
	}
	if err != nil {
		log.Fatal(err)
	}
}

func worker(ctx context.Context) error {
	n, _ := strconv.Atoi(flag.Arg(1))
	build, _ := strconv.Atoi(flag.Arg(3))
	method := flag.Arg(2)
	if (n != 10000 && n != 100000) || !slices.Contains(methods, method) || (build != 1 && build != 2) {
		return errors.New("invalid cell")
	}
	dir, err := os.MkdirTemp("", "am-hybrid-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	rows, err := evaluate(ctx, dir, n, method, build, 5)
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(rows)
}

func collect(ctx context.Context, n int, method string, build int) ([]result, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 65*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "worker", strconv.Itoa(n), method, strconv.Itoa(build))
	cmd.Stderr = os.Stderr
	data, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	var rows []result
	if err = json.Unmarshal(data, &rows); err != nil {
		return nil, err
	}
	rss := peakBytes(cmd.ProcessState)
	for i := range rows {
		rows[i].RSS = rss
	}
	return rows, nil
}

func run(ctx context.Context, dir string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		return err
	}
	f, err := os.Create(filepath.Join(dir, "results.jsonl"))
	if err != nil {
		return err
	}
	enc := json.NewEncoder(f)
	all := make([]result, 0, 72)
	var failure error
	for _, n := range []int{10000, 100000} {
		for build := 1; build <= 2; build++ {
			for _, method := range methods {
				var rows []result
				if failure == nil {
					log.Println(n, build, method)
					rows, failure = collect(ctx, n, method, build)
				}
				if failure != nil {
					for _, scope := range []int{1, 10, 100} {
						for _, readers := range []int{1, 8} {
							rows = append(rows, result{Rows: n, Scope: scope, Readers: readers, Method: method, Build: build, Status: "incomplete: " + failure.Error()})
						}
					}
				}
				for _, r := range rows {
					if err = enc.Encode(r); err != nil {
						f.Close()
						return err
					}
				}
				all = append(all, rows...)
			}
		}
	}
	if err = f.Close(); err != nil {
		return err
	}
	if failure != nil {
		return failure
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	fmt.Println(runtime.Version(), runtime.GOOS, runtime.GOARCH, "eligible for service trial:", qualifies(all))
	return nil
}

func p95(r result) int64 {
	a := make([]int64, len(r.Samples))
	for i, x := range r.Samples {
		a[i] = x.P95NS
	}
	slices.Sort(a)
	return a[len(a)/2]
}

func qualifies(rows []result) bool {
	if len(rows) != 72 {
		return false
	}
	type key struct {
		n, scope, readers, build int
		method                   string
	}
	data := map[key]result{}
	for _, r := range rows {
		if !validCell(r) || r.Status != "complete" || len(r.Samples) != 5 || len(r.Cases) != 200 || r.RSS <= 0 || r.Disk <= 0 || r.Fingerprint == "" {
			return false
		}
		data[key{r.Rows, r.Scope, r.Readers, r.Build, r.Method}] = r
	}
	if len(data) != 72 {
		return false
	}
	pass := true
	for _, r := range rows {
		get := func(m string, b int) result { return data[key{r.Rows, r.Scope, r.Readers, b, m}] }
		d := get("dense", r.Build)
		ref := data[key{r.Rows, r.Scope, 1, 1, r.Method}]
		if !reflect.DeepEqual(r.Cases, ref.Cases) || r.Fingerprint != ref.Fingerprint {
			return false
		}
		stats, err := paired(d, r)
		if err != nil {
			return false
		}
		fmt.Printf("%d %d %d %d %s p95=%dns groups=%+v\n", r.Rows, r.Scope, r.Readers, r.Build, r.Method, p95(r), stats)
		if r.Method != "hybrid" {
			continue
		}
		l, err := paired(d, get("lexical", r.Build))
		if err != nil {
			return false
		}
		gain, overLex := 0, 0
		for i := range 3 {
			x := stats[i]
			delta := x.Wins5 - x.Losses5
			if delta < -1 {
				pass = false
			}
			gain += delta
			overLex += x.Hit5 - l[i].Hit5
		}
		if gain < 8 || overLex < 0 || 2*p95(r) > 3*p95(d) || r.RSS > 2*d.RSS || r.Disk > 2*d.Disk {
			pass = false
		}
	}
	return pass
}

func validCell(r result) bool {
	if !slices.Contains(methods, r.Method) || (r.Build != 1 && r.Build != 2) || (r.Rows != 10000 && r.Rows != 100000) || (r.Scope != 1 && r.Scope != 10 && r.Scope != 100) || (r.Readers != 1 && r.Readers != 8) {
		return false
	}
	if checkDisk(r.Disk) != nil {
		return false
	}
	for _, s := range r.Samples {
		if s.P95NS <= 0 || s.QPS <= 0 {
			return false
		}
	}
	for j, x := range r.Cases {
		if x.Group != j%4 || len(x.Ranks) > 10 {
			return false
		}
		if x.Group == 3 {
			if x.Gold != -1 {
				return false
			}
		} else if x.Gold < 0 || x.Gold >= r.Rows || x.Gold%100 >= r.Scope {
			return false
		}
		for i, id := range x.Ranks {
			if id < 0 || id >= r.Rows || id%100 >= r.Scope || slices.Contains(x.Ranks[:i], id) {
				return false
			}
		}
	}
	return true
}
