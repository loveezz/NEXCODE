package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"nexcode/internal/engine"
	"os"
	"slices"
	"sync"
	"testing"
	"time"
)

type pilotExecution struct {
	started, done time.Time
}

type timedPilotExecutor struct {
	mu   sync.Mutex
	jobs map[string]pilotExecution
}

func (e *timedPilotExecutor) Execute(ctx context.Context, request engine.Request) (engine.Response, error) {
	start := time.Now()
	timer := time.NewTimer(24 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return engine.Response{}, ctx.Err()
	case <-timer.C:
	}
	e.mu.Lock()
	e.jobs[request.Code] = pilotExecution{start, time.Now()}
	e.mu.Unlock()
	out := engine.Response{}
	for range request.Runs {
		out.Results = append(out.Results, engine.Result{Stdout: "42\n"})
	}
	return out, nil
}

func pilotP95(values []float64) float64 {
	slices.Sort(values)
	return values[(len(values)*95+99)/100-1]
}

func TestPilotQueueLoad(t *testing.T) {
	if os.Getenv("NEXCODE_SIMILARITY_LOAD") != "1" {
		t.Skip("opt-in local synthetic queue experiment")
	}
	python := similarityPython(t)
	const users, waves, repeats = 8, 6, 3
	modes := []string{"disabled", "similarity"}
	for rep := range repeats {
		for offset := range modes {
			mode := modes[(rep+offset)%len(modes)]
			t.Run(fmt.Sprintf("%d/%s", rep+1, mode), func(t *testing.T) {
				executor := &timedPilotExecutor{jobs: map[string]pilotExecution{}}
				var sim string
				if mode == "similarity" {
					sim = python
				}
				handler, db := setupWithSimilarity(t, executor, sim, 64)
				var exercise int64
				if err := db.DB.QueryRow(`SELECT min(id) FROM exercises WHERE kind='python'`).Scan(&exercise); err != nil {
					t.Fatal(err)
				}
				if _, err := db.DB.Exec(`UPDATE exercises SET tests=? WHERE id=?`, `{"stdin":"","stdout":"42"}`, exercise); err != nil {
					t.Fatal(err)
				}
				cookies := make([]*http.Cookie, users)
				for i := range cookies {
					_, cookies[i] = student(t, handler, fmt.Sprintf("Учебный Нагрузочный %d", i), "SYNTHETIC", "")
				}
				route := fmt.Sprintf("/api/exercises/%d/run", exercise)
				type sample struct {
					queue, runner, response, total float64
					err                            error
				}
				var waits, runs, responses, totals []float64
				asMS := func(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }
				phase := time.Now()
				for wave := range waves {
					start := make(chan struct{})
					results := make(chan sample, users)
					for i, cookie := range cookies {
						go func() {
							code := fmt.Sprintf("def calculate(values):\n    return sum(x for x in values if x > 0)\nprint(calculate([15, 27]))\n# synthetic %d-%d\n", wave, i)
							data, _ := json.Marshal(map[string]string{"code": code})
							<-start
							begin := time.Now()
							w := request(handler, "POST", route, string(data), cookie)
							post := time.Now()
							var accepted struct{ ID int64 }
							if w.Code != 202 || json.Unmarshal(w.Body.Bytes(), &accepted) != nil {
								results <- sample{err: fmt.Errorf("submission failed: %d", w.Code)}
								return
							}
							deadline := begin.Add(5 * time.Second)
							for time.Now().Before(deadline) {
								w := request(handler, "GET", fmt.Sprintf("/api/submissions/%d", accepted.ID), "", cookie)
								var result struct{ Status string }
								if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil {
									results <- sample{err: fmt.Errorf("result read failed: %d", w.Code)}
									return
								}
								if result.Status == "passed" {
									now := time.Now()
									sent := request(handler, "POST", fmt.Sprintf("/api/exercises/%d/submit", exercise), string(data), cookie)
									if sent.Code != 202 {
										results <- sample{err: fmt.Errorf("manual submission failed: %d", sent.Code)}
										return
									}
									executor.mu.Lock()
									run := executor.jobs[code]
									executor.mu.Unlock()
									if run.started.IsZero() {
										results <- sample{err: fmt.Errorf("missing executor timing")}
										return
									}
									results <- sample{asMS(run.started.Sub(begin)), asMS(run.done.Sub(run.started)),
										asMS(post.Sub(begin)), asMS(now.Sub(begin)), nil}
									return
								}
								if result.Status != "queued" && result.Status != "running" {
									results <- sample{err: fmt.Errorf("unexpected grading status %s", result.Status)}
									return
								}
								time.Sleep(7 * time.Millisecond)
							}
							results <- sample{err: fmt.Errorf("grading deadline exceeded")}
						}()
					}
					close(start)
					for range users {
						probe := <-results
						if probe.err != nil {
							t.Error(probe.err)
							continue
						}
						waits = append(waits, probe.queue)
						runs = append(runs, probe.runner)
						responses = append(responses, probe.response)
						totals = append(totals, probe.total)
					}
					// Give the background worker a chance to start before the next wave.
					if wave+1 < waves {
						time.Sleep(136 * time.Millisecond)
					}
				}
				if len(totals) != users*waves {
					t.Fatal("missing results")
				}
				elapsed := time.Since(phase)
				var simDone int
				if err := db.DB.QueryRow(`SELECT count(*) FROM submission_similarity WHERE status='analyzed'`).Scan(&simDone); err != nil {
					t.Fatal(err)
				}
				if sim != "" && simDone == 0 {
					t.Fatal("similarity did not execute between waves")
				}
				out, _ := json.Marshal(map[string]any{"mode": mode, "repeat": rep + 1, "submitted": len(totals),
					"api_submit_p95_ms": pilotP95(responses), "submit_to_runner_p95_ms": pilotP95(waits),
					"runner_p95_ms": pilotP95(runs), "verdict_p95_ms": pilotP95(totals),
					"elapsed_ms": asMS(elapsed), "similarity_completed_between_waves": simDone})
				t.Logf("PILOT_LOAD %s", out)
			})
		}
	}
}
