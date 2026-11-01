// Package fsread 读取端点上的证据文件，并强制三条约束：只读普通文件、读取
// 有字节上限、打开前先确认类型。
//
// 约束来自 Agent 的运行位置：它以 root/SYSTEM 守护进程运行，扫描的是用户可以
// 任意改写的 home。普通用户把自己配置里的某个文件换成 FIFO，os.ReadFile 的
// open 会永久阻塞，整个发现循环停摆；把文件软链到 /dev/zero，则读取会一直
// 增长直到 OOM。这两种情况都必须被拒绝，而不是被等待。
package fsread

import (
	"errors"
	"fmt"
	"io"
	"os"
)

// DefaultMaxBytes 是单个证据文件的默认读取上限。配置与清单文件远小于这个
// 量级；超过即视为异常输入，由调用方标记来源不完整。
const DefaultMaxBytes int64 = 16 << 20

// ErrNotRegular 表示目标不是普通文件（目录、FIFO、设备、socket）。读取它们
// 要么阻塞、要么永不结束。
var ErrNotRegular = errors.New("不是普通文件")

// ErrTooLarge 表示文件超过调用方给定的字节上限。
var ErrTooLarge = errors.New("文件超过读取上限")

// ReadFile 以默认上限读取 path。
func ReadFile(path string) ([]byte, error) {
	return ReadFileLimit(path, DefaultMaxBytes)
}

// ReadFileLimit 读取 path，超过 maxBytes 或不是普通文件时报错。
func ReadFileLimit(path string, maxBytes int64) ([]byte, error) {
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBytes
	}
	// 先 Stat 再 Open：对 FIFO 调 Open 会阻塞到有写者出现，这一步必须在
	// 打开之前把非普通文件挡掉。Stat 会跟随符号链接，指向普通文件的软链
	// 仍然可用。
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: %s", ErrNotRegular, path)
	}
	if info.Size() > maxBytes {
		return nil, fmt.Errorf("%w: %s (%d > %d)", ErrTooLarge, path, info.Size(), maxBytes)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	// Stat 与 Open 之间文件可能被替换，打开后按真实文件描述符再确认一次。
	opened, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !opened.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: %s", ErrNotRegular, path)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("%w: %s (> %d)", ErrTooLarge, path, maxBytes)
	}
	return data, nil
}
