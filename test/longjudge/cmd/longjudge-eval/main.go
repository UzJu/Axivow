// Command longjudge-eval 在合成夹具上测量 100K/250K/500K 档的上下文装配。
// 它不调用真实模型，也不读写数据库；输出是确定性规则评测，不是模型准确率。
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	gen "github.com/UzJu/Axivow/test/fixtures/longjudge/generator"
	"github.com/UzJu/Axivow/test/longjudge"
)

func main() {
	var (
		profile    = flag.String("profile", "long", "夹具档位：long|xl|xxl|all")
		seed       = flag.Int64("seed", 20261103, "夹具 seed")
		out        = flag.String("out", "", "输出文件基础路径；为空时写到 stdout")
		format     = flag.String("format", "markdown", "输出格式：markdown|json")
		recent     = flag.Int("recent", longjudge.DefaultRecentWindow, "最近窗口事件数")
		relevance  = flag.Int("relevance", longjudge.DefaultRelevanceLimit, "相关性检索上限")
		segments   = flag.Int("segments", longjudge.DefaultMaxSummarySegments, "最多注入的段摘要数")
		maxBytes   = flag.Int("max-bytes", longjudge.DefaultMaxContextBytes, "上下文字节预算")
		triggers   = flag.String("triggers", "", "逗号分隔的 trigger event_id；为空时使用全部 checkpoint")
		eventCount = flag.Int("event-count", 0, "覆盖 profile 的事件数（0 表示使用 profile 默认值）")
	)
	flag.Parse()

	profiles, err := parseProfiles(*profile)
	if err != nil {
		fail(err)
	}
	if *format != "markdown" && *format != "json" {
		fail(fmt.Errorf("未知 format %q（可用 markdown|json）", *format))
	}
	triggerIDs := splitIDs(*triggers)

	fmt.Fprintln(os.Stderr, "longjudge-eval:", longjudge.Disclaimer)

	for _, name := range profiles {
		fixture, err := longjudge.Load(gen.Options{
			Seed:       *seed,
			Profile:    name,
			EventCount: *eventCount,
		})
		if err != nil {
			fail(fmt.Errorf("加载 %s 夹具: %w", name, err))
		}
		request := longjudge.Request{
			RecentWindow:       *recent,
			RelevanceLimit:     *relevance,
			MaxSummarySegments: *segments,
			MaxContextBytes:    *maxBytes,
		}
		report := longjudge.BuildReport(fixture, triggerIDs, request)

		if *out == "" {
			if len(profiles) > 1 {
				fmt.Printf("\n<!-- profile=%s -->\n\n", name)
			}
			if err := writeReport(os.Stdout, report, *format); err != nil {
				fail(err)
			}
			continue
		}
		path := outputPath(*out, string(name), *format)
		file, err := os.Create(path)
		if err != nil {
			fail(fmt.Errorf("创建输出文件 %s: %w", path, err))
		}
		writeErr := writeReport(file, report, *format)
		closeErr := file.Close()
		if writeErr != nil {
			fail(writeErr)
		}
		if closeErr != nil {
			fail(closeErr)
		}
		fmt.Fprintln(os.Stderr, "wrote", path)
	}
}

func parseProfiles(value string) ([]gen.Profile, error) {
	if value == "all" {
		return []gen.Profile{gen.ProfileLong, gen.ProfileXL, gen.ProfileXXL}, nil
	}
	parts := strings.Split(value, ",")
	profiles := make([]gen.Profile, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		profile := gen.Profile(part)
		if _, ok := gen.SpecFor(profile); !ok {
			return nil, fmt.Errorf("未知 profile %q（可用 long|xl|xxl|all）", part)
		}
		profiles = append(profiles, profile)
	}
	if len(profiles) == 0 {
		return nil, fmt.Errorf("profile 不能为空")
	}
	return profiles, nil
}

func splitIDs(value string) []string {
	parts := strings.Split(value, ",")
	ids := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part != "" {
			ids = append(ids, part)
		}
	}
	return ids
}

func outputPath(base, profile, format string) string {
	extension := "." + format
	if format == "markdown" {
		extension = ".md"
	}
	if filepath.Ext(base) != "" {
		base = strings.TrimSuffix(base, filepath.Ext(base))
	}
	return base + "." + profile + extension
}

func writeReport(file *os.File, report *longjudge.Report, format string) error {
	if format == "json" {
		return report.WriteJSON(file)
	}
	return report.WriteMarkdown(file)
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "longjudge-eval:", err)
	os.Exit(1)
}
