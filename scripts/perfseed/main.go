// Command perfseed generates a synthetic OpenAtlas database for performance and
// capacity testing. It is a test utility, not part of the shipped product.
//
// Usage:
//   go run ./scripts/perfseed --data-dir <DIR> --count 25000
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"time"

	"openatlas/internal/database"
	"openatlas/internal/model"
)

var languages = []string{"Go", "TypeScript", "Python", "JavaScript", "Rust", "Java", "C++", "C#", "Vue", "Shell", "Kotlin", "Swift", "C", "Ruby", "PHP", "Jupyter Notebook", "HTML", "CSS", "Zig", "Dart"}
var licenses = []string{"MIT", "Apache-2.0", "GPL-3.0", "BSD-3-Clause", "BSD-2-Clause", "MPL-2.0", "AGPL-3.0", "Unlicense", ""}

var topicGroups = [][]string{
	{"mcp", "mcp-server", "model-context-protocol", "ai", "claude"},
	{"claude-skills", "agent-skills", "skill", "claude-code", "llm"},
	{"ai-agent", "agent", "autonomous-agents", "langchain", "rag"},
	{"llm", "machine-learning", "deep-learning", "transformer", "pytorch"},
	{"prompt-engineering", "prompts", "chatgpt", "openai", "gpt"},
	{"cli", "developer-tools", "vscode-extension", "terminal", "productivity"},
	{"react", "vue", "frontend", "typescript", "vite"},
	{"kubernetes", "docker", "devops", "self-hosted", "infrastructure"},
	{"database", "data-engineering", "etl", "analytics", "sql"},
	{"security", "cybersecurity", "privacy", "encryption", "pentesting"},
	{"android", "ios", "flutter", "react-native", "mobile"},
	{"automation", "workflow", "ci-cd", "github-actions", "bot"},
	{"video", "audio", "image", "media", "ffmpeg"},
	{"science", "research", "bioinformatics", "visualization", "math"},
	{"awesome", "awesome-list", "curated-list", "resources", "roadmap"},
}

var descTemplates = []string{
	"A fast, lightweight %s toolkit for building modern applications. Includes CLI, library and examples.",
	"Open-source %s framework with plugin support, full documentation and active community.",
	"Production-ready %s solution written in %s. Easy to self-host and extend for your workflow.",
	"Curated collection of %s resources, tutorials and best practices updated regularly.",
	"High-performance %s server and client with caching, metrics and observability built in.",
}

func main() {
	dataDir := flag.String("data-dir", "", "target data directory")
	count := flag.Int("count", 25000, "number of synthetic repositories")
	seed := flag.Int64("seed", 20261224, "random seed")
	flag.Parse()
	if strings.TrimSpace(*dataDir) == "" {
		log.Fatal("--data-dir is required")
	}
	if err := os.MkdirAll(*dataDir, 0o750); err != nil {
		log.Fatal(err)
	}
	start := time.Now()
	store, err := database.Open(filepath.Join(*dataDir, "openatlas.db"), filepath.Join(*dataDir, "backups"))
	if err != nil {
		log.Fatalf("open db: %v", err)
	}
	defer store.Close()

	rng := rand.New(rand.NewSource(*seed))
	raws := make([]model.RawRepo, 0, *count)
	now := time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)
	for i := 0; i < *count; i++ {
		id := int64(1000000 + i)
		org := fmt.Sprintf("org%04d", i%997)
		name := fmt.Sprintf("project-%05d", i)
		group := topicGroups[rng.Intn(len(topicGroups))]
		topicCount := 3 + rng.Intn(3)
		topics := make([]string, 0, topicCount)
		for j := 0; j < topicCount; j++ {
			topics = append(topics, group[(j+rng.Intn(len(group)))%len(group)])
		}
		lang := languages[rng.Intn(len(languages))]
		desc := fmt.Sprintf(descTemplates[rng.Intn(len(descTemplates))], group[rng.Intn(len(group))], lang)
		if i%11 == 0 {
			desc += fmt.Sprintf(" 第%s批示例项目：面向中文用户的%s工具。", []string{"一", "二", "三", "四", "五"}[i%5], []string{"图像识别", "数据分析", "自动化部署", "文档处理", "智能问答"}[i%5])
		}
		stars := rng.Intn(3000)
		if rng.Float64() < 0.15 {
			stars = 3000 + rng.Intn(60000)
		}
		pushed := now.Add(-time.Duration(rng.Intn(400*24)) * time.Hour)
		created := pushed.Add(-time.Duration(30+rng.Intn(1500)) * 24 * time.Hour)
		raws = append(raws, model.RawRepo{
			ID:            id,
			FullName:      org + "/" + name,
			Owner:         org,
			Name:          name,
			Description:   desc,
			HTMLURL:       "https://github.com/" + org + "/" + name,
			Language:      lang,
			Topics:        topics,
			Stars:         int64(stars),
			Forks:         int64(stars / 12),
			OpenIssues:    int64(rng.Intn(80)),
			License:       licenses[rng.Intn(len(licenses))],
			Archived:      rng.Float64() < 0.02,
			IsFork:        rng.Float64() < 0.08,
			GitHubCreated: created.Format(time.RFC3339),
			GitHubUpdated: pushed.Format(time.RFC3339),
			GitHubPushed:  pushed.Format(time.RFC3339),
			FetchedAt:     now.Format(time.RFC3339),
		})
	}
	genDur := time.Since(start)
	upStart := time.Now()
	upserted, created, err := store.UpsertRepos(raws)
	if err != nil {
		log.Fatalf("upsert: %v", err)
	}
	upsertDur := time.Since(upStart)
	// Flush WAL before measuring on-disk footprint.
	_ = store.Optimize()
	ic, _ := store.IntegrityCheck()
	stale, _ := store.FTSStaleCount()
	stats := map[string]any{
		"count":           *count,
		"seed":            *seed,
		"upserted":        upserted,
		"created":         created,
		"generated_ms":    genDur.Milliseconds(),
		"upsert_ms":       upsertDur.Milliseconds(),
		"total_ms":        time.Since(start).Milliseconds(),
		"db_bytes":        store.MainFileSize(),
		"db_disk_bytes":   store.DBFileSize(),
		"integrity":       ic,
		"fts_stale":       stale,
		"generated_at":    time.Now().UTC().Format(time.RFC3339),
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(stats)
}