package logger

import (
	"os"
	"strings"
)

// InitFromEnv 用环境变量初始化全局 logger，让服务进程和容器共用一套策略。
//
// 目前只有一个开关：LOG_LEVEL（debug/info/warn/error），缺省或无法识别时按
// info 处理。logger 写标准输出，所以只由长期运行的服务进程调用——CLI 的
// stdout 是数据通道（例如 apikey 直接输出密钥），不能被日志污染。
func InitFromEnv(appName, version string) {
	Init(Config{
		Level:       Level(strings.ToLower(strings.TrimSpace(os.Getenv("LOG_LEVEL")))),
		AppName:     appName,
		Version:     version,
		Environment: strings.TrimSpace(os.Getenv("UNIMAP_ENV")),
	})
}
