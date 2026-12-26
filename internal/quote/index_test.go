package quote

import (
	"testing"
	"time"
)

// Sina answers the S&P and the Dow with 30 fields, the Nasdaq with 38.
func TestAShortUSIndexHasAPrice(t *testing.T) {
	const inx = "标普500指数,7430.9302,0.71,2026-12-25 02:19:46,52.4900,7396.3501,7436.5898,7393.8701,7844.5200,6316.9102,1104609283,3392323320,0,0.00,--,0.00,0.00,0.00,0.00,0,0,0.0000,0.00,0.0000,,Dec 24 01:19PM EST,7378.4399,0,1,2026"
	const ixic = "纳斯达克,25187.1508,0.63,2026-12-25 06:00:30,158.1884,25111.0483,25258.4133,25108.7196,27722.7480,20690.2500,6177668220,7614021339,0,0.00,--,0.00,0.00,0.00,0.00,0,0,0.0000,0.00,0.00,,Dec 24 02:16PM EST,25028.9624,0,1,2026,0.0000,0.0000,0.0000,0.0000,0.0000,0.0000,,"
	for _, hour := range []int{8, 11, 17, 21} { // before, in, after, closed
		at := time.Date(2026, 12, 24, hour, 0, 0, 0, newYork)
		for code, c := range map[string]struct {
			value       string
			price, prev float64
		}{"usr_inx": {inx, 7430.9302, 7378.4399}, "usr_ixic": {ixic, 25187.1508, 25028.9624}} {
			q, ok := parseSina(code, c.value, at)
			if !ok || q.Price != c.price || q.PrevClose != c.prev || q.DayClose != c.prev || q.High == 0 {
				t.Errorf("%s at %d: %v %+v", code, hour, ok, q)
			}
		}
	}
}
