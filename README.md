# sd-go-utils

星梦科技的 Go 工具库，和 Python 的 [sd-spider-utils](https://github.com/StarDreamTech/sd-spider-utils) 成对。以后会重复用到的 Go 代码放这里。

```bash
go get github.com/StarDreamTech/sd-go-utils@latest
```

要求 Go 1.27。

## 现在有的

- [httpclient](httpclient/README.md)：标准库 `net/http`、`bogdanfinn/tls-client`（Chrome 154）、`imroc/req/v3`（`ImpersonateChrome`，该版本仍是 Chrome 120），以及内存里的代理轮换。

代理轮换只挑选和记账，不抓代理、不探测网络。
