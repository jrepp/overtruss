package typed

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestProductionHazardChecks(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("the go command is not on PATH")
	}
	root := t.TempDir()
	write := func(rel, src string) {
		require.NoError(t, os.WriteFile(filepath.Join(root, rel), []byte(src), 0o600))
	}
	write("go.mod", "module example.com/hazards\n\ngo 1.24\n")
	write("hazards.go", `package hazards

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"
)

type Pool struct {
	mu       sync.RWMutex
	interval time.Duration
}

func (p *Pool) RotateBad() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.saveBad()
}

func (p *Pool) saveBad() {
	p.mu.RLock()
	defer p.mu.RUnlock()
}

func (p *Pool) RotateGood() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.saveUnlocked()
}

func (p *Pool) saveUnlocked() {}

func (p *Pool) CleanupBad(ctx context.Context, db *sql.DB) {
	defer func() {
		_, _ = db.ExecContext(ctx, "UPDATE jobs SET status='FAILED'")
	}()
	select {
	case <-ctx.Done():
		_, _ = db.ExecContext(ctx, "UPDATE jobs SET status='CANCELLED'")
	default:
	}
}

func (p *Pool) CleanupGood(ctx context.Context, db *sql.DB) {
	defer func() {
		wctx := context.WithoutCancel(ctx)
		_, _ = db.ExecContext(wctx, "UPDATE jobs SET status='FAILED'")
	}()
}

func SliceAndRuneBad(id string, pct float64, interval time.Duration) string {
	t := time.NewTicker(interval)
	defer t.Stop()
	_ = time.NewTicker(0)
	return id[:8] + string(rune(int(pct)))
}

func (p *Pool) SliceAndRuneGood(id string, idx int, interval time.Duration) string {
	if interval <= 0 {
		interval = time.Second
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	_ = time.NewTicker(p.interval)
	sum := sha256.Sum256([]byte(id))
	prefix := id
	if len(prefix) > 8 {
		prefix = prefix[:8]
	}
	return prefix + string(sum[:4]) + string(rune('a'+idx)) + strconv.Itoa(idx)
}

func URLBad(ctx context.Context, base, parent, fleetID, clusterID string) error {
	spiffe := fmt.Sprintf("spiffe://example.org/fleet/%s/cluster/%s", fleetID, clusterID)
	_, _ = url.Parse(spiffe)
	_, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/v1/"+parent+"/resources", nil)
	return err
}

func URLGood(ctx context.Context, base, parent string) error {
	_, _ = http.NewRequestWithContext(ctx, http.MethodGet, base+"/healthz", nil)
	_, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/v1/"+url.PathEscape(parent)+"/resources", nil)
	return err
}
`)

	pkgs, err := Load(t.Context(), root, []string{"."})
	require.NoError(t, err)

	cases := []struct {
		name      string
		check     string
		wantCount int
	}{
		{name: "reentrant_mutex", check: checkReentrantMutex, wantCount: 1},
		{name: "alive_cleanup_writes", check: checkAliveInCleanupWrites, wantCount: 2},
		{name: "checked_slice_bounds", check: checkCheckedSliceBounds, wantCount: 1},
		{name: "positive_ticker_interval", check: checkPositiveTickerInterval, wantCount: 2},
		{name: "numeric_rune_string", check: checkNumericRuneString, wantCount: 1},
		{name: "structured_url_construction", check: checkStructuredURLConstruction, wantCount: 2},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			findings, runErr := Run(pkgs, []string{tc.check})
			require.NoError(t, runErr)
			require.Len(t, findings, tc.wantCount, "findings=%+v", findings)
		})
	}
}
