# httpclient

`sd-go-utils/httpclient` 把以后会重复用到的两件事放在一起：换请求库，以及在内存里轮换代理。

## 请求库

| 名称 | 库 | 指纹 |
| --- | --- | --- |
| `nethttp` | 标准库 `net/http` | 无，就是 Go 自己的握手 |
| `tlsclient` | [bogdanfinn/tls-client](https://github.com/bogdanfinn/tls-client) v1.18.1 | 显式使用 Chrome 154。该版本自带默认档仍是 Chrome 150 |
| `req` | [imroc/req](https://github.com/imroc/req) v3.61.0 | `ImpersonateChrome()`，这一版仍是 Chrome 120 |

底层还有 [refraction-networking/utls](https://github.com/refraction-networking/utls)，它负责拼 ClientHello，不是完整的请求库，所以这里不单独包一层。本模块使用 Go 1.27，与当前稳定版一致，因此直接依赖 tls-client v1.18.1。

```go
import "github.com/StarDreamTech/sd-go-utils/httpclient"

result, err := httpclient.Do(ctx, httpclient.Call{
    URL:    "https://example.com",
    Client: httpclient.ClientTLS,
    Proxy:  "http://127.0.0.1:7890",
})
```

## 代理轮换

策略和 Python 库 `sd_spider_utils.ProxyRotator` 相同：`round_robin`、`random`、`least_used`、`fastest`、`weighted`。连续失败 3 次后冷却 300 秒。这里只负责挑选和记账，不抓代理、不探测。

`DoRotating` 遇到连接失败、429 或 5xx 就换下一个代理。

```go
rotator, err := httpclient.NewRotator([]string{
    "http://1.2.3.4:8080",
    "socks5://5.6.7.8:1080",
}, httpclient.StrategyLeastUsed)
result, err := httpclient.DoRotating(ctx, httpclient.Call{
    URL:    "https://example.com",
    Client: httpclient.ClientReq,
}, rotator, 0)
```
