// Package httpclient 提供可复用的代理轮换，以及三种 HTTP 客户端：
// 标准库 net/http、bogdanfinn/tls-client、imroc/req。
package httpclient

import (
	"fmt"
	"math"
	"math/rand"
	"net/url"
	"sync"
	"time"
)

// Strategies 是与 Python sd_spider_utils.ProxyRotator 相同的五种策略。
const (
	StrategyRoundRobin = "round_robin"
	StrategyRandom     = "random"
	StrategyLeastUsed  = "least_used"
	StrategyFastest    = "fastest"
	StrategyWeighted   = "weighted"
)

// Choice 是一次取出的代理。ID 与规范化后的地址相同。
type Choice struct {
	ID  string
	URL string
}

type proxyItem struct {
	url                 string
	weight              float64
	useCount            int
	avgResponse         time.Duration
	hasLatency          bool
	consecutiveFailures int
	healthy             bool
	unhealthyUntil      time.Time
}

// Rotator 在内存中轮换代理。连续失败达到阈值后冷却，冷却结束在下次取出时恢复。
// 它不访问网络，也不连接外部代理池。
type Rotator struct {
	strategy               string
	maxConsecutiveFailures int
	cooldown               time.Duration
	now                    func() time.Time
	rng                    *rand.Rand
	mu                     sync.Mutex
	order                  []string
	items                  map[string]*proxyItem
	rr                     int
}

// NewRotator 创建轮换器。strategy 为空时使用轮询。cooldown 为 0 时使用 300 秒。
func NewRotator(proxies []string, strategy string) (*Rotator, error) {
	if strategy == "" {
		strategy = StrategyRoundRobin
	}
	if !knownStrategy(strategy) {
		return nil, fmt.Errorf("不支持的轮换策略：%s", strategy)
	}
	rotator := &Rotator{
		strategy:               strategy,
		maxConsecutiveFailures: 3,
		cooldown:               300 * time.Second,
		now:                    time.Now,
		rng:                    rand.New(rand.NewSource(time.Now().UnixNano())),
		items:                  map[string]*proxyItem{},
	}
	for _, proxy := range proxies {
		if _, err := rotator.Add(proxy, 1); err != nil {
			return nil, err
		}
	}
	return rotator, nil
}

// SetCooldown 设置连续失败阈值和冷却时间，便于测试。
func (r *Rotator) SetCooldown(maxFailures int, cooldown time.Duration) {
	if maxFailures < 1 {
		maxFailures = 1
	}
	if cooldown < 0 {
		cooldown = 0
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.maxConsecutiveFailures = maxFailures
	r.cooldown = cooldown
}

// SetClock 替换当前时间，测试用来跳过冷却。
func (r *Rotator) SetClock(now func() time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.now = now
}

// SetRand 替换随机源，测试用来固定随机和加权结果。
func (r *Rotator) SetRand(rng *rand.Rand) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.rng = rng
}

// Len 返回代理数量。
func (r *Rotator) Len() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.order)
}

// Add 加入或更新代理。weight 必须大于 0。没有协议时按 http 处理。
func (r *Rotator) Add(raw string, weight float64) (string, error) {
	if weight <= 0 {
		return "", fmt.Errorf("weight 必须大于 0")
	}
	normalized, err := canonicalProxy(raw)
	if err != nil {
		return "", err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	item := r.items[normalized]
	if item == nil {
		r.order = append(r.order, normalized)
		r.items[normalized] = &proxyItem{url: normalized, weight: weight, healthy: true}
	} else {
		item.weight = weight
	}
	return normalized, nil
}

// Next 取出一个当前可用的代理，并计入使用次数。
func (r *Rotator) Next(strategy string) (Choice, error) {
	if strategy == "" {
		strategy = r.strategy
	}
	if !knownStrategy(strategy) {
		return Choice{}, fmt.Errorf("不支持的轮换策略：%s", strategy)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	ready := r.eligible()
	if len(ready) == 0 {
		return Choice{}, fmt.Errorf("没有可用代理")
	}
	item := r.choose(ready, strategy)
	item.useCount++
	return Choice{ID: item.url, URL: item.url}, nil
}

// Report 记录一次结果。成功会清掉连续失败。elapsed 用 0.9/0.1 滑动平均。
func (r *Rotator) Report(id string, success bool, elapsed time.Duration) error {
	if elapsed < 0 {
		return fmt.Errorf("elapsed 不能为负数")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	item := r.items[id]
	if item == nil {
		return fmt.Errorf("未知代理：%s", id)
	}
	if success {
		item.consecutiveFailures = 0
		item.healthy = true
		if elapsed > 0 {
			if !item.hasLatency {
				item.avgResponse = elapsed
				item.hasLatency = true
			} else {
				item.avgResponse = time.Duration(float64(item.avgResponse)*0.9 + float64(elapsed)*0.1)
			}
		}
		return nil
	}
	item.consecutiveFailures++
	if item.consecutiveFailures >= r.maxConsecutiveFailures {
		item.healthy = false
		item.unhealthyUntil = r.now().Add(r.cooldown)
	}
	return nil
}

func (r *Rotator) eligible() []*proxyItem {
	now := r.now()
	ready := make([]*proxyItem, 0, len(r.order))
	for _, id := range r.order {
		item := r.items[id]
		if !item.healthy && !now.Before(item.unhealthyUntil) {
			item.healthy = true
			item.consecutiveFailures = 0
		}
		if item.healthy {
			ready = append(ready, item)
		}
	}
	return ready
}

func (r *Rotator) choose(candidates []*proxyItem, strategy string) *proxyItem {
	switch strategy {
	case StrategyRandom:
		return candidates[r.rng.Intn(len(candidates))]
	case StrategyLeastUsed:
		best := candidates[0]
		for _, item := range candidates[1:] {
			if item.useCount < best.useCount || (item.useCount == best.useCount && item.url < best.url) {
				best = item
			}
		}
		return best
	case StrategyFastest:
		best := candidates[0]
		for _, item := range candidates[1:] {
			if latencyRank(item) < latencyRank(best) || (latencyRank(item) == latencyRank(best) && item.url < best.url) {
				best = item
			}
		}
		return best
	case StrategyWeighted:
		total := 0.0
		for _, item := range candidates {
			total += item.weight
		}
		point := r.rng.Float64() * total
		covered := 0.0
		chosen := candidates[len(candidates)-1]
		for _, item := range candidates {
			covered += item.weight
			if point <= covered {
				chosen = item
				return chosen
			}
		}
		return chosen
	default:
		item := candidates[r.rr%len(candidates)]
		r.rr++
		return item
	}
}

func latencyRank(item *proxyItem) float64 {
	if !item.hasLatency || item.avgResponse <= 0 {
		return math.Inf(1)
	}
	return float64(item.avgResponse)
}

func knownStrategy(strategy string) bool {
	switch strategy {
	case StrategyRoundRobin, StrategyRandom, StrategyLeastUsed, StrategyFastest, StrategyWeighted:
		return true
	default:
		return false
	}
}

func canonicalProxy(raw string) (string, error) {
	text := raw
	if text == "" {
		return "", fmt.Errorf("代理地址不能为空")
	}
	if !hasScheme(text) {
		text = "http://" + text
	}
	parsed, err := url.Parse(text)
	if err != nil {
		return "", fmt.Errorf("代理地址无效：%w", err)
	}
	switch parsed.Scheme {
	case "http", "https", "socks4", "socks5", "socks5h":
	default:
		return "", fmt.Errorf("不支持的代理协议：%s", parsed.Scheme)
	}
	if parsed.Hostname() == "" || parsed.Port() == "" {
		return "", fmt.Errorf("代理地址需要主机和端口")
	}
	if parsed.Path == "/" {
		parsed.Path = ""
		parsed.RawPath = ""
	}
	return parsed.String(), nil
}

func hasScheme(value string) bool {
	for i := 0; i < len(value); i++ {
		if value[i] == ':' {
			return i+2 < len(value) && value[i+1] == '/' && value[i+2] == '/'
		}
		if value[i] == '/' {
			return false
		}
	}
	return false
}
