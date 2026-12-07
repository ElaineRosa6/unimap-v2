package engine

import (
	"strings"
	"time"

	"github.com/go-resty/resty/v2"
)

// DefaultUserAgent 是没配 system.user_agent 时发往上游的 User-Agent。它比
// resty 自带的默认值更能说明请求来自哪里，也如实标明这是本服务而不是浏览器：
// 伪装成浏览器去绕限流不在这个项目要做的事里。
const DefaultUserAgent = "unimap-v2"

const (
	// DefaultRetryWaitTime 是首次重试前的等待，DefaultRetryMaxWaitTime 是退避
	// 上限。传输层失败说明请求没送达，等一下再试一次是合理的；这两个值只在开启
	// 重试后才起作用，对应 system.retry_wait_ms 与 system.retry_max_wait_ms。
	DefaultRetryWaitTime    = 200 * time.Millisecond
	DefaultRetryMaxWaitTime = 2 * time.Second
)

// HTTPOptions 是装配方注入给适配器的 HTTP 选项。
type HTTPOptions struct {
	// UserAgent 为空时用 DefaultUserAgent。
	UserAgent string
	// RetryAttempts 是传输层失败后的重试次数，<=0 表示不重试。
	RetryAttempts int
	// RetryWaitTime 与 RetryMaxWaitTime 是重试之间的退避，<=0 用内置默认值。
	// 它们是进程级一份（不像 Timeout 那样每台引擎一个）：重试节奏是部署属性，
	// 不随引擎变化。
	RetryWaitTime    time.Duration
	RetryMaxWaitTime time.Duration
	// Timeout 是单次上游请求的整体超时，<=0 表示保留适配器内置的默认值。
	//
	// 它是每台引擎一个值（配置里的 engines.<name>.timeout），所以不随 UA 与重试
	// 那份进程级选项一起下发：适配器构造时由装配方按引擎名单独设置。ConfigureResty
	// 只在它大于 0 时覆盖，因此之后为了 UA 或重试再下发一次选项，不会把已经设好的
	// 超时抹回默认值。
	Timeout time.Duration
}

// HTTPOptionsApplier 是适配器的可选能力：接收装配方下发的 HTTP 选项。和
// credentialIDSetter 同一个理由，它不进 EngineAdapter 接口——为了少数适配器
// 让所有适配器都写一个空方法不划算，也让测试替身不必跟着改。
type HTTPOptionsApplier interface {
	SetHTTPOptions(HTTPOptions)
}

// ApplyHTTPOptions 把选项交给一个适配器。适配器没实现 HTTPOptionsApplier 时
// 原样跳过并返回 false，装配方和测试据此知道这次有没有真的应用上。
func ApplyHTTPOptions(adapter EngineAdapter, opts HTTPOptions) bool {
	applier, ok := adapter.(HTTPOptionsApplier)
	if !ok {
		return false
	}
	applier.SetHTTPOptions(opts)
	return true
}

// ConfigureResty 把 HTTP 选项应用到一台 resty 客户端。七台引擎适配器共用它，
// 保证 UA、重试次数与超时在各家之间是同一套行为，而不是各写一份。
func ConfigureResty(client *resty.Client, opts HTTPOptions) {
	if client == nil {
		return
	}
	userAgent := strings.TrimSpace(opts.UserAgent)
	if userAgent == "" {
		userAgent = DefaultUserAgent
	}
	client.SetHeader("User-Agent", userAgent)

	if opts.Timeout > 0 {
		client.SetTimeout(opts.Timeout)
	}

	if opts.RetryAttempts <= 0 {
		// 保持"不重试"：一次超时的查询上游可能已经计价，重试就是再花一次额度，
		// 所以要由使用者显式打开。
		client.SetRetryCount(0)
		return
	}
	client.SetRetryCount(opts.RetryAttempts)
	waitTime := opts.RetryWaitTime
	if waitTime <= 0 {
		waitTime = DefaultRetryWaitTime
	}
	maxWaitTime := opts.RetryMaxWaitTime
	if maxWaitTime <= 0 {
		maxWaitTime = DefaultRetryMaxWaitTime
	}
	client.SetRetryWaitTime(waitTime)
	client.SetRetryMaxWaitTime(maxWaitTime)
	// 不在这里把 maxWaitTime 抬到 waitTime 之上：resty 的 jitterBackoff 本身有
	// "算出来比 min 还小就取 min"的兜底，所以 max 小于 wait 时首次等待仍然是
	// waitTime，抬不抬结果一样。max 真正决定的是第几次重试之后还能不能继续翻倍。
	// 不调用 SetRetryConditions / AddRetryCondition：resty 的默认条件是"请求本身
	// 出错"（连不上、TLS 失败、超时），恰好就是我们要重试的那一类。加上状态码
	// 条件会把 401/429/5xx 也算成可重试，凭据被拒和限流就变成了连续撞上游。
}
