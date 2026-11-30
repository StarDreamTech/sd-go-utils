package httpclient

import (
	"math/rand"
	"testing"
	"time"
)

func TestRoundRobinCycles(t *testing.T) {
	rotator, err := NewRotator([]string{"1.2.3.4:8080", "http://5.6.7.8:8080"}, "")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for i := 0; i < 4; i++ {
		choice, err := rotator.Next("")
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, choice.URL)
	}
	want := []string{
		"http://1.2.3.4:8080",
		"http://5.6.7.8:8080",
		"http://1.2.3.4:8080",
		"http://5.6.7.8:8080",
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("第 %d 个代理是 %s，期望 %s", i, got[i], want[i])
		}
	}
}

func TestLeastUsedAndFastest(t *testing.T) {
	rotator, err := NewRotator([]string{"http://1.2.3.4:1", "http://5.6.7.8:2"}, StrategyLeastUsed)
	if err != nil {
		t.Fatal(err)
	}
	first, _ := rotator.Next("")
	second, _ := rotator.Next("")
	if first.URL != "http://1.2.3.4:1" || second.URL != "http://5.6.7.8:2" {
		t.Fatalf("最少使用顺序不对：%s %s", first.URL, second.URL)
	}

	fast, err := NewRotator([]string{"http://1.2.3.4:1", "http://5.6.7.8:2"}, StrategyFastest)
	if err != nil {
		t.Fatal(err)
	}
	slow, _ := fast.Next("")
	quick, _ := fast.Next("")
	if err := fast.Report(slow.ID, true, 800*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if err := fast.Report(quick.ID, true, 20*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	choice, err := fast.Next("")
	if err != nil {
		t.Fatal(err)
	}
	if choice.URL != quick.URL {
		t.Fatalf("最快策略选了 %s，期望 %s", choice.URL, quick.URL)
	}
}

func TestCooldownThenRecover(t *testing.T) {
	rotator, err := NewRotator([]string{"http://1.2.3.4:1", "http://5.6.7.8:2"}, "")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(0, 0)
	rotator.SetClock(func() time.Time { return now })
	rotator.SetCooldown(2, 10*time.Second)
	first, _ := rotator.Next("")
	_ = rotator.Report(first.ID, false, 0)
	_ = rotator.Report(first.ID, false, 0)
	next, err := rotator.Next("")
	if err != nil {
		t.Fatal(err)
	}
	if next.URL == first.URL {
		t.Fatal("冷却中的代理仍被取出")
	}
	now = now.Add(10 * time.Second)
	recovered, err := rotator.Next("")
	if err != nil {
		t.Fatal(err)
	}
	if recovered.URL != first.URL {
		t.Fatalf("冷却结束后应恢复 %s，实际 %s", first.URL, recovered.URL)
	}
}

func TestWeightedUsesInjectedRand(t *testing.T) {
	rotator, err := NewRotator(nil, StrategyWeighted)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rotator.Add("http://1.2.3.4:1", 1); err != nil {
		t.Fatal(err)
	}
	if _, err := rotator.Add("http://5.6.7.8:2", 100); err != nil {
		t.Fatal(err)
	}
	rotator.SetRand(rand.New(rand.NewSource(1)))
	rotator.rng = rand.New(&maxSource{})
	choice, err := rotator.Next("")
	if err != nil {
		t.Fatal(err)
	}
	if choice.URL != "http://5.6.7.8:2" {
		t.Fatalf("加权结果是 %s", choice.URL)
	}
}

func TestDuplicateAddressKeepsOne(t *testing.T) {
	rotator, err := NewRotator([]string{"1.2.3.4:8080", "http://1.2.3.4:8080/"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if rotator.Len() != 1 {
		t.Fatalf("重复地址应合并，实际 %d 个", rotator.Len())
	}
}

func TestRejectsBadProxy(t *testing.T) {
	if _, err := NewRotator([]string{"ftp://1.2.3.4:1"}, ""); err == nil {
		t.Fatal("应拒绝 ftp")
	}
	rotator, err := NewRotator(nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rotator.Next(""); err == nil {
		t.Fatal("空池应失败")
	}
}

// maxSource 让 Float64 返回 1，加权抽样落到最后一个代理。
type maxSource struct{}

func (maxSource) Seed(int64) {}

func (maxSource) Uint64() uint64 { return ^uint64(0) }

func (maxSource) Int63() int64 { return 1<<62 - 1 }
