package main

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"time"
)

// main 运行短 soak：输出一行 JSON 摘要到 stdout，完整报告与采样写入
// output_dir（默认 out/agent-soak/）。判据失败返回 1，配置/用法错误返回 2。
func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	fs := flag.NewFlagSet("soak", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	configPath := fs.String("config", "", "YAML 配置路径（省略时使用内置短跑默认值）")
	soakDuration := fs.Duration("soak-duration", 0, "覆盖配置中的总时长，例如 90s")
	progressInterval := fs.Duration("progress-interval", 0, "周期性输出一行 JSON 进度样本，例如 1m；0 表示关闭")
	outputDir := fs.String("output-dir", "", "覆盖报告输出目录")
	spoolDir := fs.String("spool-dir", "", "覆盖 spool 目录（默认使用临时目录）")
	users := fs.Int("users", 0, "覆盖合成用户数")
	memProfile := fs.String("memprofile", "", "heap profile 输出前缀；非空时按 -meminterval 周期写出")
	memInterval := fs.Duration("meminterval", 10*time.Minute, "heap profile 采样间隔")
	freeMemory := fs.Bool("freememory", false, "drain 后执行 GC + FreeOSMemory 再取最终样本（区分堆保留与泄漏）")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	var cfg Config
	if *configPath != "" {
		loaded, err := LoadConfig(*configPath)
		if err != nil {
			fmt.Fprintln(os.Stderr, "soak:", err)
			return 2
		}
		cfg = loaded
	} else {
		loaded, err := Config{}.normalized()
		if err != nil {
			fmt.Fprintln(os.Stderr, "soak:", err)
			return 2
		}
		cfg = loaded
	}
	if *soakDuration > 0 {
		cfg.Duration = *soakDuration
	}
	if *progressInterval > 0 {
		cfg.ProgressInterval = *progressInterval
	}
	if *outputDir != "" {
		cfg.OutputDir = *outputDir
	}
	if *spoolDir != "" {
		cfg.SpoolDir = *spoolDir
	}
	if *users > 0 {
		cfg.Users = *users
	}
	if *memProfile != "" {
		cfg.MemProfilePrefix = *memProfile
		cfg.MemProfileInterval = *memInterval
	}
	cfg.FreeMemory = *freeMemory

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	report, samples, err := runSoak(ctx, cfg)
	if err != nil {
		fmt.Fprintln(os.Stderr, "soak 运行失败:", err)
		return 1
	}
	checkErr := Check(report, cfg)
	report.Pass = checkErr == nil

	summary, err := json.Marshal(report)
	if err != nil {
		fmt.Fprintln(os.Stderr, "soak 摘要序列化失败:", err)
		return 1
	}
	fmt.Println(string(summary))

	if err := writeArtifacts(cfg.OutputDir, report, samples); err != nil {
		fmt.Fprintln(os.Stderr, "soak 报告写入失败:", err)
		return 1
	}
	if checkErr != nil {
		fmt.Fprintln(os.Stderr, "soak 判据失败:", checkErr)
		return 1
	}
	return 0
}

// writeArtifacts 写 report.json 与 samples.csv。失败必须显式返回，不能静默。
func writeArtifacts(dir string, report Report, samples []Sample) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if err := os.WriteFile(filepath.Join(dir, "report.json"), data, 0o644); err != nil {
		return err
	}

	f, err := os.Create(filepath.Join(dir, "samples.csv"))
	if err != nil {
		return err
	}
	defer f.Close()
	w := csv.NewWriter(f)
	defer w.Flush()
	header := []string{
		"elapsed_s", "phase", "spool_depth", "spool_bytes", "write_failed",
		"corrupt_retired", "lost_tail", "capacity_dropped", "ack_rejected",
		"rss_kb", "goroutines", "fd", "heap_alloc_bytes", "heap_inuse_bytes",
		"heap_sys_bytes", "stack_inuse_bytes", "num_gc",
	}
	if err := w.Write(header); err != nil {
		return err
	}
	for _, s := range samples {
		row := []string{
			strconv.FormatFloat(s.ElapsedS, 'f', 3, 64),
			s.Phase,
			strconv.Itoa(s.Depth),
			strconv.FormatInt(s.Bytes, 10),
			strconv.FormatUint(s.WriteFailed, 10),
			strconv.FormatUint(s.CorruptRetired, 10),
			strconv.FormatUint(s.LostTail, 10),
			strconv.FormatUint(s.CapacityDropped, 10),
			strconv.FormatUint(s.AckRejected, 10),
			strconv.FormatInt(s.RSSKB, 10),
			strconv.Itoa(s.Goroutines),
			strconv.Itoa(s.FDs),
			strconv.FormatInt(s.HeapAllocBytes, 10),
			strconv.FormatInt(s.HeapInuseBytes, 10),
			strconv.FormatInt(s.HeapSysBytes, 10),
			strconv.FormatInt(s.StackInuseBytes, 10),
			strconv.FormatUint(uint64(s.NumGC), 10),
		}
		if err := w.Write(row); err != nil {
			return err
		}
	}
	w.Flush()
	return w.Error()
}
