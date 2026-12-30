package gpu

import (
	"context"
	"log"
	"net/http"
	"strconv"
	"sync"
	"time"
)

const AgentVersion = 4

const agentVersionHeader = "X-GPU-Agent"

const (
	answerWait   = 1500 * time.Millisecond
	collectLimit = 15 * time.Second
)

func ServeAgent(cfg AgentConfig) error {
	ttl := time.Duration(cfg.PollIntervalSeconds) * time.Second
	if ttl <= 0 {
		ttl = 10 * time.Second
	}
	nv := &nvidiaBackend{sysRoot: "/sys"}
	srv := &http.Server{
		Addr: cfg.Addr,
		Handler: agentHandler(
			newSource(ttl, nv.collect, nv.fallback),
			newSource(ttl, func(context.Context) ([]GPU, error) { return collectDRMSysfs("/sys"), nil }, nil),
		),
		ReadHeaderTimeout: 10 * time.Second,
	}
	return srv.ListenAndServe()
}

func agentHandler(sources ...*source) http.Handler {
	for _, s := range sources {
		go s.get()
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /gpu", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(agentVersionHeader, strconv.Itoa(AgentVersion))
		gpus, ready := collectSources(sources)
		if !ready {
			http.Error(w, "starting", http.StatusServiceUnavailable)
			return
		}
		writeJSON(w, gpus)
	})
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]bool{"ok": true})
	})
	return mux
}

func collectSources(sources []*source) (gpus []GPU, ready bool) {
	parts := make([][]GPU, len(sources))
	oks := make([]bool, len(sources))
	var wg sync.WaitGroup
	for i, s := range sources {
		wg.Add(1)
		go func() {
			defer wg.Done()
			parts[i], oks[i] = s.get()
		}()
	}
	wg.Wait()
	gpus = []GPU{}
	for i := range parts {
		if !oks[i] {
			return nil, false
		}
		gpus = append(gpus, parts[i]...)
	}
	return gpus, true
}

// A failed poll keeps the previous reading (nvidia-smi often times out under load), but only
// up to maxAge. After that the fallback lists the same cards without metrics, so that the
// positions of the other cards do not shift.
type source struct {
	ttl, maxAge, wait, limit time.Duration
	collect                  func(context.Context) ([]GPU, error)
	fallback                 func(last []GPU) []GPU

	mu      sync.Mutex
	val     []GPU
	at      time.Time
	stubs   []GPU
	failed  bool
	tried   time.Time
	running bool
	done    chan struct{}
}

func newSource(ttl time.Duration, collect func(context.Context) ([]GPU, error), fallback func([]GPU) []GPU) *source {
	return &source{ttl: ttl, maxAge: max(3*ttl, 30*time.Second), wait: answerWait, limit: collectLimit,
		collect: collect, fallback: fallback}
}

func (s *source) get() (gpus []GPU, ok bool) {
	s.mu.Lock()
	if !s.running && time.Since(s.tried) >= s.ttl {
		s.running, s.tried, s.done = true, time.Now(), make(chan struct{})
		go s.refresh(s.done)
	}
	done, left := s.done, s.wait-time.Since(s.tried)
	s.mu.Unlock()

	if left > 0 {
		t := time.NewTimer(left)
		defer t.Stop()
		select {
		case <-done:
		case <-t.C:
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case !s.at.IsZero() && time.Since(s.at) <= s.maxAge:
		return s.val, true
	case s.failed:
		return s.stubs, true
	}
	return nil, false
}

func (s *source) refresh(done chan struct{}) {
	type result struct {
		gpus []GPU
		err  error
	}
	ch := make(chan result, 1)
	ctx, cancel := context.WithTimeout(context.Background(), s.limit)
	defer cancel()
	go func() {
		gpus, err := s.collect(ctx)
		ch <- result{gpus, err}
	}()

	limit := time.NewTimer(s.limit + s.limit/10)
	defer limit.Stop()
	var r result
	select {
	case r = <-ch:
		s.store(r.gpus, r.err)
		close(done)
	case <-limit.C:
		s.store(nil, context.DeadlineExceeded)
		close(done)
		<-ch
	}
	s.mu.Lock()
	s.running = false
	s.mu.Unlock()
}

func (s *source) store(gpus []GPU, err error) {
	s.mu.Lock()
	last, was := s.val, s.failed
	s.mu.Unlock()
	var stubs []GPU
	if err != nil && s.fallback != nil {
		stubs = s.fallback(last)
	}
	if (err != nil) != was {
		if err != nil {
			log.Printf("GPU query failed: %v", err)
		} else {
			log.Printf("GPU query works again")
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failed = err != nil
	if err != nil {
		s.stubs = stubs
		return
	}
	s.val, s.at, s.stubs = gpus, time.Now(), nil
}
