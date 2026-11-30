package snowflake_test

import (
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/snowflake"
)

// noon is the instant exampleID names, so the bubble tests read IDs against the same date.
var noon = time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)

// at moves a synctest bubble's clock to t. The bubble's clock starts at 2000-01-01T00:00:00Z and only
// moves forward.
func at(t time.Time) {
	time.Sleep(time.Until(t))
}

func TestGenerator_IsTheDomainPort(t *testing.T) {
	t.Parallel()
	var _ interface{ Next() int64 } = (*snowflake.Generator)(nil)
	gen, err := snowflake.New(snowflake.Config{})
	if err != nil {
		t.Fatalf("New(Config{}) error = %v", err)
	}
	if gen == nil {
		t.Fatal("New(Config{}) = nil, want a generator")
	}
}

func TestNew_InvalidNode(t *testing.T) {
	t.Parallel()
	refused := []struct {
		name     string
		giveNode int
		wantText string
	}{
		{"below zero", -1, "90502 Invalid Snowflake node node=-1 max=1023"},
		{"above the last node", 1024, "90502 Invalid Snowflake node node=1024 max=1023"},
	}
	for _, tt := range refused {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			gen, err := snowflake.New(snowflake.Config{Node: tt.giveNode})
			if !fault.Is(err, snowflake.ErrInvalidNode) {
				t.Fatalf("New(node %d) error = %v, want ErrInvalidNode", tt.giveNode, err)
			}
			if got := err.Error(); got != tt.wantText {
				t.Errorf("New(node %d) error = %q, want %q", tt.giveNode, got, tt.wantText)
			}
			if gen != nil {
				t.Errorf("New(node %d) = %v, want nil with the error", tt.giveNode, gen)
			}
		})
	}

	accepted := []struct {
		name     string
		giveNode int
	}{
		{"first node", 0},
		{"last node", 1023},
	}
	for _, tt := range accepted {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if _, err := snowflake.New(snowflake.Config{Node: tt.giveNode}); err != nil {
				t.Errorf("New(node %d) error = %v, want nil", tt.giveNode, err)
			}
		})
	}
}

func TestNew_ClockOutsideRange(t *testing.T) {
	t.Parallel()
	t.Run("before the epoch", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			// The bubble starts in 2000, ten years before the epoch.
			_, err := snowflake.New(snowflake.Config{})
			if !fault.Is(err, snowflake.ErrClock) {
				t.Fatalf("New error = %v, want ErrClock", err)
			}
			const want = "90503 The clock is outside the ID range now=2000-01-01T00:00:00Z" +
				" from=2010-11-04T01:42:54.657Z until=2080-07-10T17:30:30.208Z"
			if got := err.Error(); got != want {
				t.Errorf("New error = %q, want %q", got, want)
			}
		})
	})
	t.Run("after the last millisecond", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			at(time.Date(2080, 7, 10, 17, 30, 30, 209_000_000, time.UTC))
			_, err := snowflake.New(snowflake.Config{})
			if !fault.Is(err, snowflake.ErrClock) {
				t.Fatalf("New error = %v, want ErrClock", err)
			}
			if got, want := err.Error(), "now=2080-07-10T17:30:30.209Z"; !strings.Contains(got, want) {
				t.Errorf("New error = %q, want it to contain %q", got, want)
			}
		})
	})
}

func TestNext_ExactIDs(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		at(noon)
		gen, err := snowflake.New(snowflake.Config{Node: 7})
		if err != nil {
			t.Fatalf("New error = %v", err)
		}

		if got, want := gen.Next(), int64(exampleID)-1; got != want {
			t.Errorf("first Next() = %d, want %d (sequence 0)", got, want)
		}
		if got, want := gen.Next(), int64(exampleID); got != want {
			t.Errorf("second Next() = %d, want %d (same millisecond, sequence 1)", got, want)
		}

		time.Sleep(time.Millisecond)
		third := snowflake.ID(gen.Next())
		if got, want := third.Time(), noon.Add(time.Millisecond); !got.Equal(want) {
			t.Errorf("third ID's Time() = %v, want %v", got, want)
		}
		if got := int64(third) & 4095; got != 0 {
			t.Errorf("third ID's sequence = %d, want 0 (a new millisecond)", got)
		}
		if got := third.Node(); got != 7 {
			t.Errorf("third ID's Node() = %d, want 7", got)
		}
	})
}

func TestNext_TimeIsTruncatedToMillisecond(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		at(noon.Add(999 * time.Microsecond))
		gen, err := snowflake.New(snowflake.Config{})
		if err != nil {
			t.Fatalf("New error = %v", err)
		}
		if got := snowflake.ID(gen.Next()).Time(); !got.Equal(noon) {
			t.Errorf("Time() at 12:00:00.000999 = %v, want %v", got, noon)
		}
	})
}

func TestNext_SequenceExhausted_NextMillisecond(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		at(noon)
		gen, err := snowflake.New(snowflake.Config{Node: 1})
		if err != nil {
			t.Fatalf("New error = %v", err)
		}

		ids := make([]snowflake.ID, 4097)
		for i := range ids {
			ids[i] = snowflake.ID(gen.Next())
		}

		last := ids[4095]
		if got := int64(last) & 4095; got != 4095 {
			t.Errorf("ids[4095] sequence = %d, want 4095", got)
		}
		if got := last.Time(); !got.Equal(noon) {
			t.Errorf("ids[4095].Time() = %v, want %v", got, noon)
		}
		next := ids[4096]
		if got := int64(next) & 4095; got != 0 {
			t.Errorf("ids[4096] sequence = %d, want 0", got)
		}
		if got, want := next.Time(), noon.Add(time.Millisecond); !got.Equal(want) {
			t.Errorf("ids[4096].Time() = %v, want %v", got, want)
		}
		for i := 1; i < len(ids); i++ {
			if ids[i] <= ids[i-1] {
				t.Fatalf("ids[%d] = %d is not greater than ids[%d] = %d", i, ids[i], i-1, ids[i-1])
			}
		}
		// Next slept on its own: nothing else moved the bubble's clock.
		if now, want := time.Now(), noon.Add(time.Millisecond); now.Before(want) {
			t.Errorf("time.Now() = %v, want it not before %v", now, want)
		}
	})
}

func TestNext_PastRange_Panics(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		at(time.Date(2080, 7, 10, 17, 30, 30, 207_000_000, time.UTC))
		gen, err := snowflake.New(snowflake.Config{})
		if err != nil {
			t.Fatalf("New error = %v", err)
		}

		time.Sleep(time.Millisecond)
		if got := recovered(gen.Next); got != nil {
			t.Fatalf("Next() at the last millisecond panicked: %v", got)
		}

		time.Sleep(time.Millisecond)
		got := recovered(gen.Next)
		err, ok := got.(error)
		if !ok {
			t.Fatalf("Next() past the range panicked with %v (%T), want an error", got, got)
		}
		if !fault.Is(err, snowflake.ErrClock) {
			t.Errorf("Next() panic = %v, want ErrClock", err)
		}
	})
}

// recovered calls f and answers what it panicked with, nil when it did not.
func recovered(f func() int64) (v any) {
	defer func() { v = recover() }()
	f()
	return nil
}

func TestNext_Concurrent_UniqueAndIncreasing(t *testing.T) {
	t.Parallel()
	const (
		goroutines = 8
		perRoutine = 20_000
		node       = 3
	)
	gen, err := snowflake.New(snowflake.Config{Node: node})
	if err != nil {
		t.Fatalf("New error = %v", err)
	}

	before := time.Now()
	ids := make([][]snowflake.ID, goroutines)
	var wg sync.WaitGroup
	for g := range ids {
		ids[g] = make([]snowflake.ID, perRoutine)
		wg.Go(func() {
			for i := range ids[g] {
				ids[g][i] = snowflake.ID(gen.Next())
			}
		})
	}
	wg.Wait()
	after := time.Now()

	lowest, highest := before.Truncate(time.Millisecond).Add(-time.Millisecond), after.Add(time.Millisecond)
	seen := make(map[snowflake.ID]struct{}, goroutines*perRoutine)
	perMillisecond := make(map[int64]int)
	for g, own := range ids {
		for i, id := range own {
			if i > 0 && id <= own[i-1] {
				t.Fatalf("goroutine %d: ids[%d] = %d is not greater than ids[%d] = %d", g, i, id, i-1, own[i-1])
			}
			if _, dup := seen[id]; dup {
				t.Fatalf("goroutine %d: ids[%d] = %d was made twice", g, i, id)
			}
			seen[id] = struct{}{}
			if got := id.Node(); got != node {
				t.Fatalf("goroutine %d: ids[%d].Node() = %d, want %d", g, i, got, node)
			}
			if got := id.Time(); got.Before(lowest) || got.After(highest) {
				t.Fatalf("goroutine %d: ids[%d].Time() = %v, want within [%v, %v]", g, i, got, lowest, highest)
			}
			perMillisecond[int64(id)>>22]++
		}
	}
	if len(seen) != goroutines*perRoutine {
		t.Errorf("distinct IDs = %d, want %d", len(seen), goroutines*perRoutine)
	}
	for ms, n := range perMillisecond {
		if n > 4096 {
			t.Errorf("millisecond %d holds %d IDs, want at most 4096", ms, n)
		}
	}
}
