package classifier

import (
	"regexp"
	"sort"
	"strings"
	"sync"
)

// Category describes one single-select top-level category.
type Category struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// Categories is the fixed, ordered category taxonomy (11 entries).
var Categories = []Category{
	{"ai", "AI 与智能体"},
	{"devtools", "开发工具"},
	{"web", "Web 与前端"},
	{"infra", "基础设施与云原生"},
	{"data", "数据与数据库"},
	{"security", "安全与隐私"},
	{"mobile", "移动与桌面"},
	{"automation", "自动化与效率"},
	{"media", "媒体与设计"},
	{"science", "科学与教育"},
	{"other", "其他项目"},
}

// ResourceTypes is the fixed, ordered resource-type taxonomy.
var ResourceTypes = []Category{
	{"mcp", "MCP 服务"},
	{"skill", "Skill 技能"},
	{"agent", "Agent 智能体"},
	{"plugin", "插件"},
	{"prompt", "Prompt 提示词"},
	{"project", "开源项目"},
}

var categoryLabels = func() map[string]string {
	m := map[string]string{}
	for _, c := range Categories {
		m[c.ID] = c.Label
	}
	return m
}()

var resourceLabels = func() map[string]string {
	m := map[string]string{}
	for _, c := range ResourceTypes {
		m[c.ID] = c.Label
	}
	return m
}()

func CategoryLabel(id string) string {
	if v, ok := categoryLabels[id]; ok {
		return v
	}
	return categoryLabels["other"]
}

func ResourceLabel(id string) string {
	if v, ok := resourceLabels[id]; ok {
		return v
	}
	return resourceLabels["project"]
}

type categoryRule struct {
	id       string
	keywords []string
}

var categoryRules = []categoryRule{
	{"ai", []string{
		"artificial intelligence", "machine learning", "deep learning", "neural network", "neural networks",
		"llm", "llms", "large language model", "large language models", "generative ai", "genai", "ai",
		"openai", "chatgpt", "claude", "gemini", "llama", "rag", "retrieval augmented generation",
		"stable diffusion", "computer vision", "nlp", "natural language processing", "pytorch", "tensorflow",
		"hugging face", "huggingface", "transformer", "transformers", "reinforcement learning", "agent",
		"agents", "agentic", "mcp", "model context protocol", "embedding", "embeddings", "vector database",
		"fine-tuning", "finetuning", "inference", "speech recognition", "text-to-speech", "text to speech",
		"voice cloning", "ai agent", "ai agents", "机器学习", "深度学习", "人工智能", "大模型", "智能体", "神经网络", "提示词",
	}},
	{"devtools", []string{
		"cli", "command line", "command-line", "terminal", "ide", "vscode", "vim", "neovim", "linter", "lint",
		"formatter", "compiler", "build tool", "build-system", "git", "github action", "github actions",
		"dev tool", "dev tools", "developer tool", "developer tools", "debugger", "debugging", "sdk",
		"boilerplate", "package manager", "devtools", "code editor", "static analysis", "code generator",
		"testing framework", "test framework", "benchmark", "profiler", "dotfiles", "版本控制", "开发工具",
	}},
	{"web", []string{
		"frontend", "front-end", "backend", "back-end", "web framework", "web server", "web app", "web application",
		"webui", "web ui", "react", "reactjs", "vue", "vuejs", "angular", "svelte", "next.js", "nextjs", "nuxt",
		"css", "html", "javascript", "typescript", "node.js", "nodejs", "browser", "http server", "full stack",
		"fullstack", "ui library", "component library", "website", "tailwind", "tailwindcss", "vite", "webpack",
		"frontend framework", "web components", "ssg", "静态网站", "前端", "后端",
	}},
	{"infra", []string{
		"kubernetes", "k8s", "docker", "container", "containers", "devops", "cloud native", "cloud-native",
		"terraform", "ansible", "nginx", "serverless", "ci/cd", "cicd", "observability", "monitoring",
		"prometheus", "grafana", "linux", "self-hosted", "self hosted", "selfhosted", "infrastructure",
		"deployment", "load balancer", "distributed system", "message queue", "helm", "proxy", "gateway",
		"virtualization", "vm", "homelab", "reverse proxy", "cloud", "aws", "azure", "gcp", "云原生", "容器",
	}},
	{"data", []string{
		"database", "databases", "sql", "nosql", "postgres", "postgresql", "mysql", "sqlite", "mongodb", "redis",
		"data engineering", "etl", "data pipeline", "analytics", "data warehouse", "big data", "spark", "flink",
		"kafka", "pandas", "data science", "data visualization", "olap", "search engine", "elasticsearch",
		"clickhouse", "duckdb", "airflow", "dbt", "data analysis", "dataset", "datasets", "数据库", "数据分析",
	}},
	{"security", []string{
		"security", "cybersecurity", "cyber security", "vulnerability", "vulnerabilities", "pentest",
		"penetration testing", "encryption", "cryptography", "privacy", "authentication", "authorization",
		"oauth", "zero trust", "malware", "firewall", "ctf", "capture the flag", "reverse engineering",
		"secrets", "secret management", "password manager", "iam", "siem", "security audit", "secure", "xss",
		"zero-knowledge", "e2ee", "end-to-end encryption", "安全", "隐私", "加密", "渗透测试",
	}},
	{"mobile", []string{
		"android", "ios", "flutter", "react native", "swiftui", "kotlin", "mobile app", "mobile application",
		"desktop app", "desktop application", "electron", "tauri", "macos", "macos app", "windows app",
		"cross-platform app", "android app", "ios app", "mobile", "desktop", "pwa", "wails", "gtk", "qt",
		"移动端", "桌面应用", "桌面端",
	}},
	{"automation", []string{
		"automation", "automate", "workflow", "workflow automation", "rpa", "cron", "scheduler", "n8n", "zapier",
		"scraper", "web scraping", "scraping", "bot", "bots", "productivity", "browser automation",
		"task automation", "playwright", "puppeteer", "selenium", "home assistant", "iot", "smart home",
		"workflow engine", "webhook", "webhooks", "自动化", "工作流", "效率",
	}},
	{"media", []string{
		"image", "images", "video", "videos", "audio", "music", "design", "graphics", "3d", "animation",
		"ffmpeg", "media player", "photo", "photos", "illustration", "svg", "canvas", "drawing", "color",
		"font", "podcast", "streaming", "renderer", "rendering", "shader", "shaders", "screenshot", "gif",
		"图像", "视频", "音频", "设计", "媒体", "动画",
	}},
	{"science", []string{
		"science", "scientific", "research", "education", "educational", "learning", "tutorial", "tutorials",
		"course", "academic", "paper", "papers", "simulation", "math", "mathematics", "physics", "chemistry",
		"biology", "astronomy", "notebook", "notebooks", "jupyter", "university", "school", "knowledge",
		"awesome list", "curated list", "book", "books", "科学", "教育", "教程", "学习",
	}},
}

type asciiKeyword struct {
	kw string
	re *regexp.Regexp
}

type compiledRule struct {
	id string
	// ascii patterns are word-boundary regexps; substrings catch CJK and symbol keywords.
	// Each ASCII keyword keeps its lower-case literal so a cheap strings.Contains
	// pre-filter can skip the regexp engine for keywords absent from the text.
	ascii      []asciiKeyword
	substrings []string
}

var compiledCategoryRules = func() []compiledRule {
	out := make([]compiledRule, 0, len(categoryRules))
	for _, r := range categoryRules {
		cr := compiledRule{id: r.id}
		for _, kw := range r.keywords {
			if isASCIIWord(kw) {
				lower := strings.ToLower(kw)
				cr.ascii = append(cr.ascii, asciiKeyword{
					kw: lower,
					re: regexp.MustCompile(`(?i)(^|[^a-z0-9])` + regexp.QuoteMeta(lower) + `([^a-z0-9]|$)`),
				})
			} else {
				cr.substrings = append(cr.substrings, strings.ToLower(kw))
			}
		}
		out = append(out, cr)
	}
	return out
}()

func isASCIIWord(s string) bool {
	for _, r := range s {
		if r < 32 || r > 126 {
			return false
		}
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == ' ' || r == '-' || r == '.') {
			return false
		}
	}
	return s != ""
}

func normalizeField(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}

func categoryHits(rule compiledRule, text string) int {
	if text == "" {
		return 0
	}
	n := 0
	for _, a := range rule.ascii {
		if !strings.Contains(text, a.kw) {
			continue
		}
		if a.re.MatchString(text) {
			n++
		}
	}
	for _, sub := range rule.substrings {
		if strings.Contains(text, sub) {
			n++
		}
	}
	return n
}

// CategoryScores returns deterministic weighted scores for all categories (used by tests and diagnostics).
func CategoryScores(name string, topics []string, desc, language string) map[string]int {
	scores := map[string]int{}
	nameL := normalizeField(name)
	descL := normalizeField(desc)
	topicsL := normalizeField(strings.Join(topics, " "))
	langL := normalizeField(language)
	for _, rule := range compiledCategoryRules {
		score := 0
		if n := categoryHits(rule, nameL); n > 0 {
			score += 4 + n
		}
		if n := categoryHits(rule, topicsL); n > 0 {
			score += 3 + n
		}
		if n := categoryHits(rule, descL); n > 0 {
			score += 1 + min(n, 3)
		}
		if score > 0 {
			scores[rule.id] = score
		}
	}
	// A few stable language hints only apply when the text did not already classify the repo.
	if langL == "jupyter notebook" {
		scores["science"] += 4
		scores["data"] += 2
	}
	return scores
}

// Classify assigns one category and one resource type. Deterministic, no AI.
func Classify(name string, topics []string, desc, language string) (string, string) {
	return ClassifyCategory(name, topics, desc, language), ClassifyResourceType(name, topics, desc)
}

func ClassifyCategory(name string, topics []string, desc, language string) string {
	scores := CategoryScores(name, topics, desc, language)
	if len(scores) == 0 {
		return "other"
	}
	bestID := ""
	bestScore := 0
	// Iterate in taxonomy order so ties favor earlier categories deterministically.
	for _, c := range Categories {
		if s, ok := scores[c.ID]; ok {
			if s > bestScore {
				bestScore = s
				bestID = c.ID
			}
		}
	}
	if bestID == "" {
		return "other"
	}
	return bestID
}

var wordRegexCache sync.Map // lower-case word -> *regexp.Regexp

func wordRegexp(w string) *regexp.Regexp {
	key := strings.ToLower(w)
	if v, ok := wordRegexCache.Load(key); ok {
		return v.(*regexp.Regexp)
	}
	re := regexp.MustCompile(`(?i)(^|[^a-z0-9])` + regexp.QuoteMeta(key) + `([^a-z0-9]|$)`)
	actual, _ := wordRegexCache.LoadOrStore(key, re)
	return actual.(*regexp.Regexp)
}

func anyWord(text string, words ...string) bool {
	for _, w := range words {
		if !strings.Contains(text, strings.ToLower(w)) {
			continue
		}
		if wordRegexp(w).MatchString(text) {
			return true
		}
	}
	return false
}

func normalizeTopics(topics []string) string {
	out := make([]string, 0, len(topics))
	for _, t := range topics {
		t = normalizeField(t)
		if t != "" {
			out = append(out, t)
		}
	}
	return " " + strings.Join(out, " ") + " "
}

// ClassifyResourceType applies the priority mcp > skill > agent > plugin > prompt > project.
func ClassifyResourceType(name string, topics []string, desc string) string {
	nameL := normalizeField(name)
	descL := normalizeField(desc)
	topicL := normalizeTopics(topics)
	combined := nameL + " " + topicL + " " + descL

	// MCP: explicit protocol or MCP server/client naming.
	if anyWord(combined, "mcp") || strings.Contains(combined, "model context protocol") {
		return "mcp"
	}
	for _, t := range topics {
		tl := normalizeField(t)
		if tl == "mcp" || strings.HasPrefix(tl, "mcp-") || strings.HasSuffix(tl, "-mcp") {
			return "mcp"
		}
	}

	// Skill: Claude/agent skills, SKILL.md, skills collections.
	skill := false
	for _, t := range topics {
		tl := normalizeField(t)
		if tl == "claude-skills" || tl == "agent-skills" || tl == "claude-skill" || tl == "agent-skill" || tl == "skills" || tl == "skill" {
			skill = true
		}
	}
	if anyWord(nameL, "skills", "skill") || strings.Contains(nameL, "-skills") || strings.Contains(nameL, "-skill") {
		skill = true
	}
	if strings.Contains(descL, "claude skill") || strings.Contains(descL, "agent skill") || strings.Contains(descL, "skill.md") || strings.Contains(descL, "skills for claude") || strings.Contains(descL, "claude code skill") {
		skill = true
	}
	if skill {
		return "skill"
	}

	// Agent: explicit AI agent projects/frameworks (not generic "agent" in monitoring).
	agent := false
	for _, t := range topics {
		tl := normalizeField(t)
		switch tl {
		case "ai-agent", "ai-agents", "agent", "agents", "agentic", "agentic-ai", "llm-agent", "llm-agents", "multi-agent", "agent-framework", "ai-agent-framework", "coding-agent", "autonomous-agents", "claude-code-agent", "agent-skills":
			agent = true
		}
	}
	if anyWord(nameL, "agent", "agents", "agentic") || strings.Contains(nameL, "-agent") || strings.Contains(nameL, "-agents") || strings.HasPrefix(nameL, "agent-") {
		agent = true
	}
	if anyWord(descL, "ai agent", "ai agents", "autonomous agent", "autonomous agents", "agent framework", "agentic", "multi-agent", "llm agent", "coding agent", "agents.md") {
		agent = true
	}
	if agent {
		return "agent"
	}

	// Plugin: editor/browser plugin packages.
	plugin := false
	for _, t := range topics {
		tl := normalizeField(t)
		if tl == "plugin" || tl == "plugins" || strings.Contains(tl, "-plugin") || strings.Contains(tl, "-plugins") || tl == "obsidian-plugin" || tl == "vscode-plugin" {
			plugin = true
		}
	}
	if anyWord(nameL, "plugin", "plugins") || strings.HasSuffix(nameL, "-plugin") || strings.HasSuffix(nameL, "-plugins") || strings.HasPrefix(nameL, "plugin-") {
		plugin = true
	}
	if strings.Contains(descL, "plugin for") || strings.Contains(descL, "plugins for") || strings.Contains(descL, "插件") {
		plugin = true
	}
	if plugin {
		return "plugin"
	}

	// Prompt: prompt collections, prompt libraries, prompt engineering.
	prompt := false
	for _, t := range topics {
		tl := normalizeField(t)
		if tl == "prompt" || tl == "prompts" || tl == "prompt-engineering" || tl == "awesome-prompts" || strings.Contains(tl, "prompt") {
			prompt = true
		}
	}
	if anyWord(nameL, "prompt", "prompts") || strings.Contains(nameL, "prompt-") || strings.Contains(nameL, "-prompt") || strings.Contains(nameL, "-prompts") {
		prompt = true
	}
	if strings.Contains(descL, "prompt collection") || strings.Contains(descL, "prompt library") || strings.Contains(descL, "prompts for") || strings.Contains(descL, "prompt engineering") || strings.Contains(descL, "提示词") {
		prompt = true
	}
	if prompt {
		return "prompt"
	}
	return "project"
}

// SortedKeys is a deterministic helper for diagnostics.
func SortedKeys(m map[string]int) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}