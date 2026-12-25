package quote

import (
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type counted struct{ a atomic.Int32 }

func (c *counted) RoundTrip(r *http.Request) (*http.Response, error) {
	if strings.Contains(r.URL.String(), "sh600000") {
		c.a.Add(1)
	}
	f := strings.Repeat(",0", 32)
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`var hq_str_sh600000="n,10,10,10` + f[6:] + `";`))}, nil
}

// With coins listed a closed market is left alone, but not for a code
// forgotten: it has no price to show.
func TestAForgottenCodeIsAskedForAgain(t *testing.T) {
	asked := &counted{}
	s := New(&http.Client{Transport: asked}, false, nil)
	saturday := time.Date(2026, 12, 26, 4, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return saturday }
	codes := []string{"sh600000", "cc_btc"}
	refresh := func() int32 {
		s.Refresh(codes, nil)
		s.wg.Wait()
		return asked.a.Load()
	}
	first := refresh()
	if first == 0 || refresh() != first {
		t.Fatal("asked", first, "then", asked.a.Load())
	}
	s.Forget([]string{"sh600000"})
	if refresh() == first {
		t.Error("not asked for again")
	}
}
