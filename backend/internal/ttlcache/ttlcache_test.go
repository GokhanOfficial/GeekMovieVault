package ttlcache

import (
	"testing"
	"testing/synctest"
	"time"
)

func TestEntriesExpire(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var c Cache[string, int]
		if _, ok := c.Get("a"); ok {
			t.Fatal("the zero value reported a hit")
		}
		c.Put("a", 1, time.Now().Add(time.Minute), 10)
		time.Sleep(time.Minute - time.Nanosecond)
		if v, ok := c.Get("a"); !ok || v != 1 {
			t.Fatalf("a = %d, %v before its end", v, ok)
		}
		time.Sleep(time.Nanosecond)
		if _, ok := c.Get("a"); ok || c.Len() != 0 {
			t.Fatal("an expired entry was returned or kept")
		}
	})
}

func TestAFullCacheEvictsExpiredEntriesFirst(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var c Cache[int, int]
		now := time.Now()
		c.Put(1, 1, now.Add(time.Second), 3)
		c.Put(2, 2, now.Add(time.Hour), 3)
		c.Put(3, 3, now.Add(2*time.Hour), 3)
		time.Sleep(time.Second)

		c.Put(4, 4, now.Add(3*time.Hour), 3) // 1 has expired
		for _, key := range []int{2, 3, 4} {
			if _, ok := c.Get(key); !ok {
				t.Fatalf("%d is gone although an expired entry could go", key)
			}
		}
		c.Put(4, 5, now.Add(3*time.Hour), 3) // an existing key needs no room
		c.Put(5, 5, now.Add(3*time.Hour), 3) // 2 would expire next
		if _, ok := c.Get(2); ok || c.Len() != 3 {
			t.Fatalf("2 kept = %v, %d entries, want the soonest to expire gone and 3 left", ok, c.Len())
		}
		c.Clear()
		if c.Len() != 0 {
			t.Fatal("Clear left entries")
		}
	})
}
