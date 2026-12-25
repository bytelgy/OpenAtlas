package github

// DomainQueriesVersion identifies the curated domain/query table below. Bump it
// whenever queries or thresholds change so reports and seeds can be traced.
const DomainQueriesVersion = "2026-12-25.1"

// SearchQuery is one predefined GitHub Search API query used by the built-in collector.
type SearchQuery struct {
	ID    string
	Query string
}

// Domain is one versioned coverage group in the catalog's query plan. Queries are
// deliberately bounded to high-signal GitHub topic/name qualifiers; OpenAtlas never
// scans all of GitHub and never crawls README files, star history or other platforms.
type Domain struct {
	ID      string
	Label   string
	// Category is the primary classifier category this domain feeds (for coverage
	// reporting and minimum-per-domain retention). "vision" maps to ai/media.
	Category string
	// MinStars documents the inclusion threshold used by this domain's queries.
	MinStars int
	Queries  []SearchQuery
}

// Domains is the single versioned definition of all collection queries.
var Domains = []Domain{
	{
		ID: "ai", Label: "AI、智能体与 AI 生态资源", Category: "ai", MinStars: 100,
		Queries: []SearchQuery{
			{"ai-agents", "topic:ai-agent stars:>300"},
			{"mcp", "topic:mcp stars:>100"},
			{"mcp-servers", "mcp-server in:name,description stars:>300"},
			{"claude-skills", "claude-skills in:name,description stars:>100"},
			{"agent-skills", "agent-skills in:name,description stars:>100"},
			{"llm", "topic:llm stars:>1000"},
			{"machine-learning", "topic:machine-learning stars:>1000"},
			{"deep-learning", "topic:deep-learning stars:>1000"},
			{"generative-ai", "topic:generative-ai stars:>500"},
			{"rag", "topic:rag stars:>300"},
			{"prompt", "prompt in:name,description stars:>300"},
			{"prompt-engineering", "topic:prompt-engineering stars:>300"},
		},
	},
	{
		ID: "vision", Label: "机器视觉与图像处理", Category: "ai", MinStars: 50,
		Queries: []SearchQuery{
			{"computer-vision", "topic:computer-vision stars:>1000"},
			{"opencv", "opencv in:name,description stars:>2000"},
			{"machine-vision", "topic:machine-vision stars:>50"},
			{"image-processing", "topic:image-processing stars:>500"},
		},
	},
	{
		ID: "devtools", Label: "开发工具", Category: "devtools", MinStars: 500,
		Queries: []SearchQuery{
			{"cli", "topic:cli stars:>1000"},
			{"developer-tools", "topic:developer-tools stars:>1000"},
			{"vscode-extension", "topic:vscode-extension stars:>500"},
			{"terminal", "terminal in:name,description stars:>1000"},
		},
	},
	{
		ID: "web", Label: "Web 与前端", Category: "web", MinStars: 500,
		Queries: []SearchQuery{
			{"frontend", "topic:frontend stars:>1000"},
			{"react", "topic:react stars:>2000"},
			{"vue", "topic:vue stars:>1000"},
			{"web-framework", "topic:web-framework stars:>500"},
		},
	},
	{
		ID: "infra", Label: "基础设施与云原生", Category: "infra", MinStars: 500,
		Queries: []SearchQuery{
			{"kubernetes", "topic:kubernetes stars:>1000"},
			{"docker", "topic:docker stars:>1000"},
			{"self-hosted", "topic:self-hosted stars:>1000"},
			{"devops", "topic:devops stars:>1000"},
		},
	},
	{
		ID: "data", Label: "数据与数据库", Category: "data", MinStars: 500,
		Queries: []SearchQuery{
			{"database", "topic:database stars:>1000"},
			{"data-engineering", "topic:data-engineering stars:>500"},
			{"data-visualization", "topic:data-visualization stars:>500"},
		},
	},
	{
		ID: "security", Label: "安全与隐私", Category: "security", MinStars: 500,
		Queries: []SearchQuery{
			{"security", "topic:security stars:>1000"},
			{"cybersecurity", "topic:cybersecurity stars:>500"},
			{"privacy", "topic:privacy stars:>500"},
		},
	},
	{
		ID: "mobile", Label: "移动与桌面", Category: "mobile", MinStars: 1000,
		Queries: []SearchQuery{
			{"android", "topic:android stars:>1000"},
			{"electron", "topic:electron stars:>1000"},
			{"flutter", "topic:flutter stars:>1000"},
		},
	},
	{
		ID: "automation", Label: "自动化与效率", Category: "automation", MinStars: 500,
		Queries: []SearchQuery{
			{"automation", "topic:automation stars:>500"},
			{"workflow", "topic:workflow stars:>500"},
			{"productivity", "topic:productivity stars:>1000"},
		},
	},
	{
		ID: "industrial", Label: "工业自动化（PLC/SCADA）", Category: "automation", MinStars: 50,
		Queries: []SearchQuery{
			{"plc", "topic:plc stars:>100"},
			{"scada", "topic:scada stars:>50"},
		},
	},
	{
		ID: "robotics", Label: "机器人与 ROS/ROS2", Category: "robotics", MinStars: 100,
		Queries: []SearchQuery{
			{"robotics", "topic:robotics stars:>300"},
			{"ros", "topic:ros stars:>200"},
			{"ros2", "topic:ros2 stars:>100"},
			{"slam", "topic:slam stars:>300"},
			{"ardupilot", "ardupilot in:name,description stars:>1000"},
			{"px4", "px4 in:name,description stars:>1000"},
		},
	},
	{
		ID: "embedded", Label: "嵌入式与电子", Category: "embedded", MinStars: 200,
		Queries: []SearchQuery{
			{"embedded", "topic:embedded stars:>500"},
			{"firmware", "topic:firmware stars:>500"},
			{"arduino", "topic:arduino stars:>300"},
			{"esp32", "topic:esp32 stars:>500"},
			{"electronics", "topic:electronics stars:>200"},
		},
	},
	{
		ID: "systems", Label: "操作系统与网络", Category: "systems", MinStars: 200,
		Queries: []SearchQuery{
			{"operating-system", "topic:operating-system stars:>200"},
			{"linux-kernel", "\"linux kernel\" in:description stars:>3000"},
			{"networking", "topic:networking stars:>500"},
			{"openwrt", "topic:openwrt stars:>50"},
		},
	},
	{
		ID: "games", Label: "游戏与图形引擎", Category: "games", MinStars: 500,
		Queries: []SearchQuery{
			{"game-engine", "topic:game-engine stars:>500"},
			{"game-development", "topic:game-development stars:>500"},
			{"godot", "topic:godot stars:>500"},
		},
	},
	{
		ID: "engineering", Label: "CAD/CAE/EDA 工业软件", Category: "engineering", MinStars: 50,
		Queries: []SearchQuery{
			{"cad", "topic:cad stars:>200"},
			{"eda", "topic:eda stars:>50"},
			{"pcb", "topic:pcb stars:>100"},
			{"freecad", "freecad in:name,description stars:>500"},
			{"kicad", "kicad in:name,description stars:>300"},
			{"cfd", "topic:cfd stars:>100"},
		},
	},
	{
		ID: "gis", Label: "地理信息与测绘", Category: "gis", MinStars: 200,
		Queries: []SearchQuery{
			{"gis", "topic:gis stars:>300"},
			{"geospatial", "topic:geospatial stars:>300"},
			{"qgis", "qgis in:name,description stars:>300"},
		},
	},
	{
		ID: "media", Label: "媒体与设计", Category: "media", MinStars: 500,
		Queries: []SearchQuery{
			{"video", "topic:video stars:>500"},
			{"design", "topic:design stars:>500"},
		},
	},
	{
		ID: "science", Label: "科学与教育", Category: "science", MinStars: 500,
		Queries: []SearchQuery{
			{"education", "topic:education stars:>1000"},
			{"science", "topic:science stars:>500"},
			{"awesome", "topic:awesome stars:>3000"},
		},
	},
	{
		ID: "health", Label: "医疗与健康信息", Category: "health", MinStars: 200,
		Queries: []SearchQuery{
			{"medical", "topic:medical stars:>200"},
			{"healthcare", "topic:healthcare stars:>200"},
			{"bioinformatics", "topic:bioinformatics stars:>300"},
		},
	},
	{
		ID: "finance", Label: "金融科技", Category: "finance", MinStars: 200,
		Queries: []SearchQuery{
			{"finance", "topic:finance stars:>300"},
			{"fintech", "topic:fintech stars:>200"},
			{"algorithmic-trading", "topic:algorithmic-trading stars:>300"},
		},
	},
}

// DefaultQueries flattens the versioned domain table in deterministic order.
func DefaultQueries() []SearchQuery {
	var out []SearchQuery
	for _, d := range Domains {
		out = append(out, d.Queries...)
	}
	return out
}

// DomainStats summarizes a domain for diagnostics and coverage reports.
type DomainStats struct {
	ID       string
	Label    string
	Category string
	MinStars int
	Queries  int
}

// DomainSummary returns one row per coverage domain.
func DomainSummary() []DomainStats {
	out := make([]DomainStats, 0, len(Domains))
	for _, d := range Domains {
		out = append(out, DomainStats{ID: d.ID, Label: d.Label, Category: d.Category, MinStars: d.MinStars, Queries: len(d.Queries)})
	}
	return out
}