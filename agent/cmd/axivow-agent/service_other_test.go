//go:build !windows

package main

import (
	"context"
	"testing"
)

// 非 Windows 下 runWindowsService 必须报告“不是服务”，且不能执行 run。
func TestRunWindowsServiceNotService(t *testing.T) {
	called := false
	served, err := runWindowsService(serviceName, nil, func(context.Context) error {
		called = true
		return nil
	})
	if served {
		t.Fatal("非 Windows 平台不应进入服务模式")
	}
	if err != nil {
		t.Fatalf("非 Windows 平台 runWindowsService 返回错误：%v", err)
	}
	if called {
		t.Fatal("非服务模式下不应执行 run")
	}
}

// 服务名必须与后端安装脚本注册的 Windows 服务名一致。
func TestServiceNameMatchesInstaller(t *testing.T) {
	if serviceName != "AxivowAgent" {
		t.Fatalf("serviceName = %q，期望 AxivowAgent", serviceName)
	}
}
