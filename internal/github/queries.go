package github

// SearchQuery is one predefined GitHub Search API query used by the built-in collector.
type SearchQuery struct {
	ID    string
	Query string
}

// DefaultQueries cover all eleven OpenAtlas categories plus the AI ecosystem
// resource types (MCP / Skill / Agent / Plugin / Prompt). Each query asks for the
// most-starred projects matching curated GitHub topic or name qualifiers.
func DefaultQueries() []SearchQuery {
	return []SearchQuery{
		// AI & agents (including resource types)
		{"ai-agents", "topic:ai-agent stars:>300"},
		{"ai-agents-2", "topic:agents stars:>1000"},
		{"mcp", "topic:mcp stars:>100"},
		{"mcp-servers", "mcp-server in:name,description stars:>300"},
		{"claude-skills", "claude-skills in:name,description stars:>100"},
		{"agent-skills", "agent-skills in:name,description stars:>100"},
		{"llm", "topic:llm stars:>1000"},
		{"llm-2", "llm in:name,description stars:>2000"},
		{"machine-learning", "topic:machine-learning stars:>1000"},
		{"deep-learning", "topic:deep-learning stars:>1000"},
		{"generative-ai", "topic:generative-ai stars:>500"},
		{"rag", "topic:rag stars:>300"},
		{"prompt", "prompt in:name,description stars:>300"},
		{"prompt-engineering", "topic:prompt-engineering stars:>300"},
		// Dev tools
		{"cli", "topic:cli stars:>1000"},
		{"developer-tools", "topic:developer-tools stars:>1000"},
		{"vscode-extension", "topic:vscode-extension stars:>500"},
		{"terminal", "terminal in:name,description stars:>1000"},
		// Web
		{"frontend", "topic:frontend stars:>1000"},
		{"react", "topic:react stars:>2000"},
		{"vue", "topic:vue stars:>1000"},
		{"web-framework", "topic:web-framework stars:>500"},
		// Infra
		{"kubernetes", "topic:kubernetes stars:>1000"},
		{"docker", "topic:docker stars:>1000"},
		{"self-hosted", "topic:self-hosted stars:>1000"},
		{"devops", "topic:devops stars:>1000"},
		// Data
		{"database", "topic:database stars:>1000"},
		{"data-engineering", "topic:data-engineering stars:>500"},
		{"data-visualization", "topic:data-visualization stars:>500"},
		// Security
		{"security", "topic:security stars:>1000"},
		{"cybersecurity", "topic:cybersecurity stars:>500"},
		{"privacy", "topic:privacy stars:>500"},
		// Mobile & desktop
		{"android", "topic:android stars:>1000"},
		{"electron", "topic:electron stars:>1000"},
		{"flutter", "topic:flutter stars:>1000"},
		// Automation & productivity
		{"automation", "topic:automation stars:>500"},
		{"workflow", "topic:workflow stars:>500"},
		{"productivity", "topic:productivity stars:>1000"},
		// Media & design
		{"video", "topic:video stars:>500"},
		{"design", "topic:design stars:>500"},
		{"image-processing", "topic:image-processing stars:>500"},
		// Science & education
		{"education", "topic:education stars:>1000"},
		{"science", "topic:science stars:>500"},
		{"awesome", "topic:awesome stars:>3000"},
	}
}