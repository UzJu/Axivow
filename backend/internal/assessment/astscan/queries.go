package astscan

import (
	"embed"
	"fmt"
)

// 查询只捕获调用、赋值、声明和 import 节点，source→sink 判定与同文件变量
// 传播由 Go 侧完成，避免把规则逻辑分散在 .scm 中。
//
//go:embed rules/*.scm
var queryFS embed.FS

func mustQuery(name string) string {
	data, err := queryFS.ReadFile("rules/" + name)
	if err != nil {
		panic("astscan: 读取内嵌查询失败: " + err.Error())
	}
	if len(data) == 0 {
		panic(fmt.Sprintf("astscan: 内嵌查询 %s 为空", name))
	}
	return string(data)
}
