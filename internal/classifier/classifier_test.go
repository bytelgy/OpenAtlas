package classifier

import "testing"

func TestCategoryClassification(t *testing.T) {
	cases := []struct {
		name     string
		repoName string
		topics   []string
		desc     string
		lang     string
		want     string
	}{
		{"ai-agent", "agent-framework", []string{"ai-agent", "llm"}, "Build autonomous AI agents with tool use", "Python", "ai"},
		{"ai-chinese", "chat-robot", []string{"llm"}, "基于大模型的中文智能体框架", "Python", "ai"},
		{"devtools", "golangci-lint", []string{"cli", "linter"}, "Fast linters runner for Go", "Go", "devtools"},
		{"web", "vite", []string{"frontend", "vue"}, "Next generation frontend tooling", "TypeScript", "web"},
		{"infra", "kube-prometheus", []string{"kubernetes", "monitoring"}, "Monitor Kubernetes clusters", "Go", "infra"},
		{"data", "duckdb", []string{"database", "sql"}, "In-process analytical database", "C++", "data"},
		{"security", "vaultwarden", []string{"security", "password-manager"}, "Unofficial Bitwarden compatible server", "Rust", "security"},
		{"mobile", "flutter", []string{"android", "ios", "flutter"}, "Build apps for any screen", "Dart", "mobile"},
		{"automation", "n8n", []string{"automation", "workflow"}, "Workflow automation for technical teams", "TypeScript", "automation"},
		{"media", "ffmpeg", []string{"video", "audio"}, "Mirror of FFmpeg multimedia framework", "C", "media"},
		{"science", "jupyter", []string{"notebook", "education"}, "Interactive computing notebooks for science", "Jupyter Notebook", "science"},
		{"other", "some-tool", []string{"utility"}, "A small helper for daily tasks", "Go", "other"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cat, _ := Classify(tc.repoName, tc.topics, tc.desc, tc.lang)
			if cat != tc.want {
				t.Fatalf("Classify(%q) category = %q, want %q (scores=%v)", tc.repoName, cat, tc.want, CategoryScores(tc.repoName, tc.topics, tc.desc, tc.lang))
			}
		})
	}
}

func TestCategoryDeterministic(t *testing.T) {
	name, topics, desc, lang := "awesome-ml", []string{"machine-learning", "web"}, "A web frontend and machine learning toolkit", "Python"
	want, _ := Classify(name, topics, desc, lang)
	for i := 0; i < 50; i++ {
		got, _ := Classify(name, topics, desc, lang)
		if got != want {
			t.Fatalf("non-deterministic classification: %q vs %q", got, want)
		}
	}
}

func TestResourceTypePriority(t *testing.T) {
	cases := []struct {
		name   string
		repo   string
		topics []string
		desc   string
		want   string
	}{
		{"mcp-over-agent", "mcp-server-github", []string{"mcp", "ai-agent"}, "MCP server for GitHub with agent tools", "mcp"},
		{"mcp-in-desc", "context7", []string{"docs"}, "An MCP server that provides up-to-date documentation", "mcp"},
		{"skill", "anthropic-skills", []string{"claude-skills"}, "Claude skills collection for document workflows", "skill"},
		{"skill-name", "my-skills", []string{"claude"}, "Useful SKILL.md examples", "skill"},
		{"agent", "autogpt", []string{"agents", "llm"}, "An autonomous AI agent platform", "agent"},
		{"agent-name", "coding-agent-cli", []string{}, "CLI tool", "agent"},
		{"plugin", "obsidian-git", []string{"obsidian-plugin"}, "Git plugin for Obsidian", "plugin"},
		{"plugin-desc", "some-extension", []string{}, "A plugin for browsers", "plugin"},
		{"prompt", "awesome-prompts", []string{"prompts", "prompt-engineering"}, "Curated prompt collection", "prompt"},
		{"prompt-chinese", "prompt-hub", []string{}, "中文提示词仓库", "prompt"},
		{"project", "ripgrep", []string{"search", "cli"}, "Recursively search directories for a regex pattern", "project"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ClassifyResourceType(tc.repo, tc.topics, tc.desc); got != tc.want {
				t.Fatalf("ClassifyResourceType(%q) = %q, want %q", tc.repo, got, tc.want)
			}
		})
	}
}

func TestLabelsAndTaxonomy(t *testing.T) {
	if len(Categories) != 19 {
		t.Fatalf("expected 19 categories, got %d", len(Categories))
	}
	if len(ResourceTypes) != 6 {
		t.Fatalf("expected 6 resource types, got %d", len(ResourceTypes))
	}
	if CategoryLabel("ai") != "AI 与智能体" || CategoryLabel("unknown") != "其他项目" {
		t.Fatalf("unexpected category labels")
	}
	if CategoryLabel("robotics") == "" || CategoryLabel("embedded") == "" || CategoryLabel("systems") == "" ||
		CategoryLabel("games") == "" || CategoryLabel("engineering") == "" || CategoryLabel("gis") == "" ||
		CategoryLabel("health") == "" || CategoryLabel("finance") == "" {
		t.Fatalf("new domain category labels missing")
	}
	if !ValidCategory("robotics") || !ValidCategory("other") || ValidCategory("bogus") || ValidCategory("") {
		t.Fatalf("ValidCategory mismatch")
	}
	if Categories[len(Categories)-1].ID != "other" {
		t.Fatalf("other must be the last category")
	}
	if ResourceLabel("mcp") != "MCP 服务" || ResourceLabel("project") != "公开项目" || ResourceLabel("x") != "公开项目" {
		t.Fatalf("unexpected resource labels")
	}
	// New domain classifier coverage.
	domainCases := []struct{ name string; topics []string; desc, lang, want string }{
		{"ros2-nav", []string{"ros2", "robotics", "slam"}, "Robot navigation stack for ROS 2", "C++", "robotics"},
		{"stm32-hal", []string{"embedded", "stm32", "firmware"}, "Embedded firmware drivers for STM32", "C", "embedded"},
		{"openwrt-pkg", []string{"openwrt", "networking"}, "OpenWrt package feed and router networking tools", "Shell", "systems"},
		{"godot-rogue", []string{"godot", "game-development", "gamedev"}, "A roguelike game built with the Godot game engine", "GDScript", "games"},
		{"kicad-symbols", []string{"kicad", "eda", "pcb"}, "KiCad schematic symbols and PCB footprints", "", "engineering"},
		{"qgis-plugin", []string{"qgis", "gis", "geospatial"}, "QGIS plugin for geospatial analysis and maps", "Python", "gis"},
		{"dicom-viewer", []string{"dicom", "medical", "healthcare"}, "Medical imaging DICOM viewer for clinical use", "TypeScript", "health"},
		{"trading-engine", []string{"fintech", "trading", "finance"}, "Algorithmic trading engine and backtesting for quantitative finance", "Python", "finance"},
	}
	for _, tc := range domainCases {
		if got := ClassifyCategory(tc.name, tc.topics, tc.desc, tc.lang); got != tc.want {
			t.Errorf("ClassifyCategory(%s)=%q want %q scores=%v", tc.name, got, tc.want, CategoryScores(tc.name, tc.topics, tc.desc, tc.lang))
		}
	}
	// Priority order is part of the product contract.
	wantOrder := []string{"mcp", "skill", "agent", "plugin", "prompt", "project"}
	for i, id := range wantOrder {
		if ResourceTypes[i].ID != id {
			t.Fatalf("resource type order[%d] = %q, want %q", i, ResourceTypes[i].ID, id)
		}
	}
}

func TestWordBoundaries(t *testing.T) {
	// "ai" must not match inside "email" or "maintain".
	cat := ClassifyCategory("email-tool", []string{"email"}, "Send and maintain email templates", "Go")
	if cat == "ai" {
		t.Fatalf("false positive ai category for email tool: scores=%v", CategoryScores("email-tool", []string{"email"}, "Send and maintain email templates", "Go"))
	}
}