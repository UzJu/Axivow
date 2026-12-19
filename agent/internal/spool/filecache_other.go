//go:build !linux && !darwin

package spool

import "os"

// disableFileCache 与 dropFileCache 在 Windows 等平台为空操作：系统文件缓存是
// 全局 standby list，不计入进程工作集或 Job Object 内存限制；
// FILE_FLAG_NO_BUFFERING 要求写入按扇区对齐，不适用于现有记录帧布局。
func disableFileCache(*os.File) error { return nil }

func dropFileCache(*os.File) error { return nil }
