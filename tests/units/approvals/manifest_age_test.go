package approvals_test

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"go.g3deon.com/pkgs/approvals"
	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/tests/units/approvals/internal/fixture"
)

// DEVOPS-562 (founder decision 21, review D-4 to D-6): every body carries a signed issuedAt, and
// Verify refuses every receipt once the head passed as trust is older than Config.MaxManifestAge.

const day = 24 * time.Hour

func unix(sec int64) time.Time { return time.Unix(sec, 0).UTC() }

// nextBodyAt is nextBody with another issuedAt (Unix seconds), threshold 2.
func nextBodyAt(m *approvals.Manifest, version int, issuedAt int64, keys ...doc) []byte {
	d := m.Digest()
	body := fixture.BodyDoc(deployment, version, b64(d[:]), 2, keys...)
	body["issuedAt"] = issuedAt
	return fixture.Canonical(body)
}

// withoutIssuedAt is a body document without its issuedAt member.
func withoutIssuedAt(d doc) doc { delete(d, "issuedAt"); return d }

// receiptAt is the world's receipt for a statement issued 10 seconds before now and valid for 2
// minutes, signed by k_p1: a receipt Verify can accept at now whatever the age of the head.
func (w *world) receiptAt(t testing.TB, now time.Time) []byte {
	t.Helper()
	d := w.stmtDoc(t)
	d["issuedAt"] = now.Unix() - 10
	d["expiresAt"] = now.Unix() - 10 + 120
	return receiptFor(d, "k_p1", appr1)
}

func wantStale(t *testing.T, err error, reason string, version uint64) {
	t.Helper()
	if !fault.Is(err, approvals.ErrManifestStale) {
		t.Fatalf("error = %v, want ErrManifestStale reason=%s", err, reason)
	}
	if want := " reason=" + reason + " version=" + strconv.FormatUint(version, 10); !strings.HasSuffix(err.Error(), want) {
		t.Errorf("error = %q, want it to end with %q", err, want)
	}
}

func maxAge(d time.Duration) func(*approvals.Config) {
	return func(c *approvals.Config) { c.MaxManifestAge = d }
}

func TestNewVerifier_MaxManifestAge(t *testing.T) {
	t.Parallel()
	// 0 takes 30 days: observable through CheckFresh at the edges.
	t.Run("0 takes 720 hours", func(t *testing.T) {
		t.Parallel()
		w := newWorld(t)
		issued := w.m.IssuedAt()
		if err := w.v.CheckFresh(w.m, issued.Add(720*time.Hour-time.Second)); err != nil {
			t.Errorf("one second before 30 days: error = %v, want accepted", err)
		}
		wantStale(t, w.v.CheckFresh(w.m, issued.Add(720*time.Hour)), "Too old", 1)
	})
	for name, d := range map[string]time.Duration{"24 hours": 24 * time.Hour, "2160 hours": 2160 * time.Hour} {
		t.Run(name+" is accepted", func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, maxAge(d))
			issued := w.m.IssuedAt()
			if err := w.v.CheckFresh(w.m, issued.Add(d-time.Second)); err != nil {
				t.Errorf("just inside: error = %v", err)
			}
			wantStale(t, w.v.CheckFresh(w.m, issued.Add(d)), "Too old", 1)
		})
	}
	for _, tt := range []struct {
		name   string
		give   time.Duration
		reason string
	}{
		{"24 hours minus a second", 24*time.Hour - time.Second, "Below the minimum"},
		{"2160 hours plus a second", 2160*time.Hour + time.Second, "Above the maximum"},
		{"negative", -1, "Negative"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			cfg := validConfig()
			cfg.MaxManifestAge = tt.give
			_, err := approvals.NewVerifier(cfg)
			wantConfigFault(t, err, "MaxManifestAge", tt.reason)
			for _, leak := range []string{"86399", "23h59m59s", "2160", "7776001", "-1"} {
				if strings.Contains(err.Error(), leak) {
					t.Errorf("error %q holds the value (%q)", err, leak)
				}
			}
		})
	}
}

func TestManifest_IssuedAtIsRequired(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	g := fixture.Canonical(withoutIssuedAt(fixture.BodyDoc(deployment, 1, "", 2, genesisKeys()...)))
	d := w.m.Digest()
	s := fixture.Canonical(withoutIssuedAt(fixture.BodyDoc(deployment, 2, b64(d[:]), 2, genesisKeys()...)))
	t.Run("OpenGenesis", func(t *testing.T) {
		t.Parallel()
		_, _, err := openWith(t, g, sign12...)
		wantManifest(t, err, "Missing member", 0)
	})
	t.Run("ReviewGenesis", func(t *testing.T) {
		t.Parallel()
		_, err := approvals.ReviewGenesis(deployment, g)
		wantManifest(t, err, "Missing member", 0)
	})
	t.Run("Next", func(t *testing.T) {
		t.Parallel()
		_, err := w.m.Next(w.v, fixture.Envelope(s, sign12...))
		wantManifest(t, err, "Missing member", 0)
	})
	t.Run("Review", func(t *testing.T) {
		t.Parallel()
		_, err := w.m.Review(s)
		wantManifest(t, err, "Missing member", 0)
	})
}

func TestManifest_InvalidIssueTime(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	for _, tt := range []struct {
		name string
		give any
	}{
		{"a string", "1764613480"},
		{"negative", -1},
		{"true", true},
		{"an object", map[string]any{}},
		{"null", nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			g := fixture.BodyDoc(deployment, 1, "", 2, genesisKeys()...)
			g["issuedAt"] = tt.give
			gb := fixture.Canonical(g)
			_, _, err := openWith(t, gb, sign12...)
			wantManifest(t, err, "Invalid issue time", 1)
			_, err = approvals.ReviewGenesis(deployment, gb)
			wantManifest(t, err, "Invalid issue time", 1)
			d := w.m.Digest()
			s := fixture.BodyDoc(deployment, 2, b64(d[:]), 2, genesisKeys()...)
			s["issuedAt"] = tt.give
			sb := fixture.Canonical(s)
			_, err = w.m.Review(sb)
			wantManifest(t, err, "Invalid issue time", 2)
			_, err = w.m.Next(w.v, fixture.Envelope(sb, sign12...))
			wantManifest(t, err, "Invalid issue time", 2)
		})
	}
	// A float, an exponent and a number past 2^53-1 never reach the rule: the reader refuses the body.
	for _, lit := range []string{"1.5", "1e9", "9007199254740992"} {
		t.Run("the literal "+lit, func(t *testing.T) {
			t.Parallel()
			body := []byte(strings.Replace(string(w.body), `"issuedAt":1764613480`, `"issuedAt":`+lit, 1))
			if string(body) == string(w.body) {
				t.Fatal("the body was not changed")
			}
			_, _, err := openWith(t, body, sign12...)
			wantManifest(t, err, "Malformed body", 0)
			_, err = approvals.ReviewGenesis(deployment, body)
			wantManifest(t, err, "Malformed body", 0)
		})
	}
	for _, ok := range []int64{0, 9007199254740991} {
		t.Run("accepted: "+strconv.FormatInt(ok, 10), func(t *testing.T) {
			t.Parallel()
			g := fixture.BodyDoc(deployment, 1, "", 2, genesisKeys()...)
			g["issuedAt"] = ok
			_, m, err := openWith(t, fixture.Canonical(g), sign12...)
			if err != nil {
				t.Fatalf("OpenGenesis error = %v, want accepted", err)
			}
			if !m.IssuedAt().Equal(unix(ok)) {
				t.Errorf("IssuedAt = %v, want %v", m.IssuedAt(), unix(ok))
			}
		})
	}
	// Judged after the deployment and before the keys.
	t.Run("after the deployment", func(t *testing.T) {
		t.Parallel()
		g := fixture.BodyDoc("mejia-test", 1, "", 2, genesisKeys()...)
		g["issuedAt"] = -1
		_, err := approvals.ReviewGenesis(deployment, fixture.Canonical(g))
		wantManifest(t, err, "Wrong deployment", 1)
	})
	t.Run("before the keys", func(t *testing.T) {
		t.Parallel()
		g := fixture.BodyDoc(deployment, 1, "", 2)
		g["issuedAt"] = -1
		_, err := approvals.ReviewGenesis(deployment, fixture.Canonical(g))
		wantManifest(t, err, "Invalid issue time", 1)
	})
}

func TestManifest_IssuedAtIsReported(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	got := w.m.IssuedAt()
	if want := unix(fixture.ManifestIssuedAt); !got.Equal(want) || got.Location() != time.UTC || got.Nanosecond() != 0 {
		t.Errorf("IssuedAt = %v (%v), want %v in UTC, whole seconds", got, got.Location(), want)
	}
	m2, err := w.m.Next(w.v, fixture.Envelope(nextBodyAt(w.m, 2, 1766341480, genesisKeys()...), sign12...))
	if err != nil {
		t.Fatal(err)
	}
	if want := unix(1766341480); !m2.IssuedAt().Equal(want) {
		t.Errorf("IssuedAt of version 2 = %v, want %v", m2.IssuedAt(), want)
	}
}

// A successor that changes nothing but its version, previous and issuedAt is legal: it is how the
// administrators keep an unchanged deployment trusted. (manifest_test.go already accepts a version
// 3 with version 2's keys, "a version 3 that changes nothing".)
func TestNext_ANoChangeSuccessorIsLegal(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	refreshed := fixture.ManifestIssuedAt + 20*86400
	body := nextBodyAt(w.m, 2, refreshed, genesisKeys()...)
	m2, err := w.m.Next(w.v, fixture.Envelope(body, sign12...))
	if err != nil {
		t.Fatalf("Next error = %v, want a no-change refresh accepted", err)
	}
	if m2.Version() != 2 || !m2.IssuedAt().Equal(unix(refreshed)) {
		t.Errorf("version %d issued %v", m2.Version(), m2.IssuedAt())
	}
	c, err := w.m.Review(body)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Added) != 0 || len(c.Revoked) != 0 || c.FromThreshold != c.ToThreshold || c.FromActiveAdmins != c.ToActiveAdmins {
		t.Errorf("Change = %+v, want nothing added, revoked or changed", c)
	}
	if !c.FromIssuedAt.Equal(unix(fixture.ManifestIssuedAt)) || !c.ToIssuedAt.Equal(unix(refreshed)) {
		t.Errorf("Change times = %v, %v, want %v, %v", c.FromIssuedAt, c.ToIssuedAt, unix(fixture.ManifestIssuedAt), unix(refreshed))
	}
}

func TestNext_AnIssueTimeMayGoBack(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	earlier := fixture.ManifestIssuedAt - 5*86400
	body := nextBodyAt(w.m, 2, earlier, genesisKeys()...)
	if _, err := w.m.Next(w.v, fixture.Envelope(body, sign12...)); err != nil {
		t.Fatalf("Next error = %v, want accepted", err)
	}
	c, err := w.m.Review(body)
	if err != nil {
		t.Fatalf("Review error = %v", err)
	}
	if !c.ToIssuedAt.Before(c.FromIssuedAt) || !c.ToIssuedAt.Equal(unix(earlier)) {
		t.Errorf("Change times = %v -> %v, want a time that goes back", c.FromIssuedAt, c.ToIssuedAt)
	}
}

// Next, OpenGenesis, Review and ReviewGenesis take no clock: a Host replays a chain of any age.
func TestNext_NeverJudgesTheAge(t *testing.T) {
	t.Parallel()
	tenYearsBefore := testIssuedAt.Unix() - 10*365*86400
	w := newWorldIssued(t, tenYearsBefore)
	m2, err := w.m.Next(w.v, fixture.Envelope(nextBodyAt(w.m, 2, tenYearsBefore+86400, genesisKeys()...), sign12...))
	if err != nil {
		t.Fatalf("a successor ten years old: error = %v", err)
	}
	const year2100 = 4102444800
	m3, err := m2.Next(w.v, fixture.Envelope(nextBodyAt(m2, 3, year2100, genesisKeys()...), sign12...))
	if err != nil {
		t.Fatalf("a successor dated in 2100: error = %v", err)
	}
	if !m3.IssuedAt().Equal(unix(year2100)) {
		t.Errorf("IssuedAt = %v", m3.IssuedAt())
	}
	if _, err := approvals.ReviewGenesis(deployment, w.body); err != nil {
		t.Errorf("ReviewGenesis of an old genesis: error = %v", err)
	}
}

func TestVerify_ManifestTooOld(t *testing.T) {
	t.Parallel()
	for name, mod := range map[string]func(*approvals.Config){"the default of 30 days": nil, "a configured 48 hours": maxAge(48 * time.Hour)} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var mods []func(*approvals.Config)
			age := 30 * day
			if mod != nil {
				mods, age = append(mods, mod), 48*time.Hour
			}
			w := newWorld(t, mods...)
			issued := w.m.IssuedAt()
			just := issued.Add(age - time.Second)
			if _, err := w.v.Verify(w.receiptAt(t, just), w.want(), w.m, just); err != nil {
				t.Errorf("one second before the edge: error = %v, want accepted", err)
			}
			edge := issued.Add(age)
			_, err := w.v.Verify(w.receiptAt(t, edge), w.want(), w.m, edge)
			wantStale(t, err, "Too old", 1)
			_, err = w.v.Verify(w.receiptAt(t, edge.Add(day)), w.want(), w.m, edge.Add(day))
			wantStale(t, err, "Too old", 1)
		})
	}
}

func TestVerify_ManifestIssuedInTheFuture(t *testing.T) {
	t.Parallel()
	const headIssued int64 = 1764700000
	for name, tt := range map[string]struct {
		mod  func(*approvals.Config)
		skew time.Duration
	}{
		"the default skew of 30 seconds":  {nil, 30 * time.Second},
		"a configured skew of 60 seconds": {func(c *approvals.Config) { c.ClockSkew = time.Minute }, time.Minute},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var mods []func(*approvals.Config)
			if tt.mod != nil {
				mods = append(mods, tt.mod)
			}
			w := newWorldIssued(t, headIssued, mods...)
			edge := unix(headIssued).Add(-tt.skew) // issuedAt = now + ClockSkew
			if _, err := w.v.Verify(w.receiptAt(t, edge), w.want(), w.m, edge); err != nil {
				t.Errorf("issuedAt = now + ClockSkew: error = %v, want accepted", err)
			}
			before := edge.Add(-time.Second) // issuedAt = now + ClockSkew + 1 s
			_, err := w.v.Verify(w.receiptAt(t, before), w.want(), w.m, before)
			wantStale(t, err, "Issued in the future", 1)
		})
	}
}

func TestVerify_ManifestAgeIsJudgedBeforeTheReceipt(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	now := w.m.IssuedAt().Add(30 * day)
	emptyArgs := w.want()
	emptyArgs.Args = nil
	for name, tt := range map[string]struct {
		receipt []byte
		want    approvals.Expected
	}{
		"an empty receipt":       {nil, w.want()},
		"a malformed receipt":    {[]byte(`{"x":1}`), w.want()},
		"invalid want.Args":      {w.receiptAt(t, now), emptyArgs},
		"a valid receipt":        {w.receiptAt(t, now), w.want()},
		"a receipt of a bad key": {receiptFor(w.stmtDoc(t), "k_nobody", appr1), w.want()},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, err := w.v.Verify(tt.receipt, tt.want, w.m, now)
			wantStale(t, err, "Too old", 1)
		})
	}
	// A call bug is still the first answer.
	t.Run("trust nil", func(t *testing.T) {
		t.Parallel()
		_, err := w.v.Verify(w.receiptAt(t, now), w.want(), nil, now)
		wantCallBug(t, err, "trust")
	})
	t.Run("a partial binding", func(t *testing.T) {
		t.Parallel()
		want := w.want()
		want.Nonce = []byte("0123456789abcdef")
		_, err := w.v.Verify(w.receiptAt(t, now), want, w.m, now)
		wantCallBug(t, err, "want.IssuedAt")
	})
	t.Run("an incomplete want", func(t *testing.T) {
		t.Parallel()
		want := w.want()
		want.Host = ""
		_, err := w.v.Verify(w.receiptAt(t, now), want, w.m, now)
		wantCallBug(t, err, "want.Host")
	})
}

func wantCallBug(t *testing.T, err error, argument string) {
	t.Helper()
	if !fault.Is(err, approvals.ErrInvalidCall) || !strings.HasSuffix(err.Error(), " argument="+argument) {
		t.Errorf("error = %v, want ErrInvalidCall argument=%s", err, argument)
	}
}

// Only the head's age counts: an old genesis is no obstacle once a fresh version 2 is the head.
func TestVerify_OnlyTheHeadsAgeCounts(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	g := w.m.IssuedAt().Unix()
	m2, err := w.m.Next(w.v, fixture.Envelope(nextBodyAt(w.m, 2, g+29*86400, genesisKeys()...), sign12...))
	if err != nil {
		t.Fatal(err)
	}
	now := unix(g + 31*86400)
	r := w.receiptAt(t, now)
	if _, err := w.v.Verify(r, w.want(), m2, now); err != nil {
		t.Errorf("with the fresh version 2 as trust: error = %v, want accepted", err)
	}
	_, err = w.v.Verify(r, w.want(), w.m, now)
	wantStale(t, err, "Too old", 1)
}

func TestVerify_ARefreshRestoresApprovals(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	now := w.m.IssuedAt().Add(31 * day)
	r := w.receiptAt(t, now)
	_, err := w.v.Verify(r, w.want(), w.m, now)
	wantStale(t, err, "Too old", 1)
	refresh, err := w.m.Next(w.v, fixture.Envelope(nextBodyAt(w.m, 2, now.Unix(), genesisKeys()...), sign12...))
	if err != nil {
		t.Fatalf("Next to a no-change refresh: error = %v", err)
	}
	if _, err := w.v.Verify(r, w.want(), refresh, now); err != nil {
		t.Errorf("the same receipt under the refresh: error = %v, want accepted", err)
	}
}

func TestCheckFresh(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	issued := w.m.IssuedAt()
	t.Run("the same edges and faults as Verify", func(t *testing.T) {
		t.Parallel()
		if err := w.v.CheckFresh(w.m, issued); err != nil {
			t.Errorf("at issuedAt: error = %v", err)
		}
		if err := w.v.CheckFresh(w.m, issued.Add(-30*time.Second)); err != nil {
			t.Errorf("issuedAt = now + ClockSkew: error = %v", err)
		}
		wantStale(t, w.v.CheckFresh(w.m, issued.Add(-31*time.Second)), "Issued in the future", 1)
		if err := w.v.CheckFresh(w.m, issued.Add(30*day-time.Second)); err != nil {
			t.Errorf("one second before 30 days: error = %v", err)
		}
		wantStale(t, w.v.CheckFresh(w.m, issued.Add(30*day)), "Too old", 1)
	})
	t.Run("call bugs", func(t *testing.T) {
		t.Parallel()
		var nilVerifier *approvals.Verifier
		wantCallBug(t, nilVerifier.CheckFresh(w.m, issued), "v")
		wantCallBug(t, w.v.CheckFresh(nil, issued), "trust")
		other := newWorldIssued(t, fixture.ManifestIssuedAt+1)
		wantCallBug(t, w.v.CheckFresh(other.m, issued), "trust")
		wantCallBug(t, w.v.CheckFresh(w.m, time.Time{}), "now")
	})
	// The early warning: CheckFresh with now plus the lead fails before Verify does. The lead is the
	// smaller of 7 days and a quarter of MaxManifestAge.
	for name, tt := range map[string]struct {
		age, lead time.Duration
	}{
		"the default: a week":          {30 * day, 7 * day},
		"a 1-day setting: 6 hours":     {day, 6 * time.Hour},
		"a 20-day setting: 5 days":     {20 * day, 5 * day},
		"the 90-day maximum: one week": {90 * day, 7 * day},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, maxAge(tt.age))
			now := w.m.IssuedAt().Add(tt.age - tt.lead + time.Second)
			if _, err := w.v.Verify(w.receiptAt(t, now), w.want(), w.m, now); err != nil {
				t.Fatalf("Verify at now: error = %v, want accepted", err)
			}
			wantStale(t, w.v.CheckFresh(w.m, now.Add(tt.lead)), "Too old", 1)
			early := w.m.IssuedAt().Add(tt.age - tt.lead - time.Second)
			if err := w.v.CheckFresh(w.m, early.Add(tt.lead)); err != nil {
				t.Errorf("one second before the lead: error = %v, want accepted", err)
			}
		})
	}
	// A lead of a week on a 1-day setting would fail all the time: that is why the lead is a fraction.
	t.Run("a week is no lead for a 1-day setting", func(t *testing.T) {
		t.Parallel()
		w := newWorld(t, maxAge(day))
		now := w.m.IssuedAt()
		if err := w.v.CheckFresh(w.m, now); err != nil {
			t.Fatal(err)
		}
		wantStale(t, w.v.CheckFresh(w.m, now.Add(7*day)), "Too old", 1)
	})
}

func TestReview_ReportsIssueTimes(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	to := fixture.ManifestIssuedAt + 7*86400
	c, err := w.m.Review(nextBodyAt(w.m, 2, to, genesisKeys()...))
	if err != nil {
		t.Fatal(err)
	}
	if !c.FromIssuedAt.Equal(unix(fixture.ManifestIssuedAt)) || !c.ToIssuedAt.Equal(unix(to)) ||
		c.FromIssuedAt.Location() != time.UTC || c.ToIssuedAt.Location() != time.UTC {
		t.Errorf("Change times = %v, %v, want %v, %v in UTC", c.FromIssuedAt, c.ToIssuedAt, unix(fixture.ManifestIssuedAt), unix(to))
	}
}

func TestReviewGenesis_ReportsIssueTime(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	c, err := approvals.ReviewGenesis(deployment, w.body)
	if err != nil {
		t.Fatal(err)
	}
	if !c.FromIssuedAt.IsZero() || !c.ToIssuedAt.Equal(unix(fixture.ManifestIssuedAt)) {
		t.Errorf("Change times = %v, %v, want the zero time and %v", c.FromIssuedAt, c.ToIssuedAt, unix(fixture.ManifestIssuedAt))
	}
}

// R2-2: Host builds the CheckFresh lead from the effective setting, which a Config that left
// MaxManifestAge at 0 does not hold, so the Verifier reports it.
func TestVerifier_MaxManifestAge(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct{ set, want time.Duration }{
		"0 is the default of 30 days": {0, 30 * day},
		"24 hours":                    {day, day},
		"20 days":                     {20 * day, 20 * day},
		"90 days":                     {90 * day, 90 * day},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, maxAge(tt.set))
			got := w.v.MaxManifestAge()
			if got != tt.want {
				t.Fatalf("MaxManifestAge() = %v, want %v", got, tt.want)
			}
			// It is the setting CheckFresh judges by.
			issued := w.m.IssuedAt()
			if err := w.v.CheckFresh(w.m, issued.Add(got-time.Second)); err != nil {
				t.Errorf("one second before the age: error = %v", err)
			}
			wantStale(t, w.v.CheckFresh(w.m, issued.Add(got)), "Too old", 1)
		})
	}
	t.Run("a nil verifier has no setting", func(t *testing.T) {
		t.Parallel()
		var v *approvals.Verifier
		if got := v.MaxManifestAge(); got != 0 {
			t.Errorf("MaxManifestAge() on nil = %v, want 0", got)
		}
	})
}

// The documented lead, min(7 days, MaxManifestAge / 4), computed from the accessor alone: a Host
// that keeps the default gets a week, not the 0 that Config.MaxManifestAge / 4 gives.
func TestVerifier_MaxManifestAgeGivesTheCheckFreshLead(t *testing.T) {
	t.Parallel()
	lead := func(v *approvals.Verifier) time.Duration { return min(7*day, v.MaxManifestAge()/4) }
	for name, tt := range map[string]struct{ set, lead time.Duration }{
		"the default":    {0, 7 * day},
		"a 1-day":        {day, 6 * time.Hour},
		"a 20-day":       {20 * day, 5 * day},
		"the 90-day max": {90 * day, 7 * day},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, maxAge(tt.set))
			l := lead(w.v)
			if l != tt.lead {
				t.Fatalf("lead = %v, want %v", l, tt.lead)
			}
			age := w.v.MaxManifestAge()
			now := w.m.IssuedAt().Add(age - l + time.Second)
			if err := w.v.CheckFresh(w.m, now); err != nil {
				t.Fatalf("CheckFresh at now: error = %v", err)
			}
			wantStale(t, w.v.CheckFresh(w.m, now.Add(l)), "Too old", 1)
			if err := w.v.CheckFresh(w.m, now.Add(-2*time.Second).Add(l)); err != nil {
				t.Errorf("before the lead: error = %v", err)
			}
		})
	}
}
