package compiler

type bizServiceSpec struct {
	group    string
	suffixes []string
	geosite  string
	mrsTag   string
}

var sharedBizSuffixes = map[string][]string{
	"AI": {
		"openai.com", "chatgpt.com", "anthropic.com", "claude.ai", "claude.com",
		"claudecdn.com", "claudecontent.com", "oaistatic.com", "oaiusercontent.com",
		"sora.com", "perplexity.ai", "x.ai", "grok.com", "copilot.microsoft.com",
		"sydney.bing.com", "mistral.ai", "poe.com", "midjourney.com",
		"huggingface.co", "civitai.com",
	},
	"Gemini & Antigravity": {
		"gemini.google.com", "gemini.google", "aistudio.google.com", "ai.studio",
		"deepmind.google", "deepmind.com", "antigravity.dev", "antigravity.google",
		"notebooklm.google",
	},
	"YouTube": {
		"youtube.com", "ytimg.com", "googlevideo.com", "youtu.be",
		"youtubei.googleapis.com", "yt3.ggpht.com", "yt4.ggpht.com",
		"gvt1.com", "1e100.net", "googleusercontent.com",
	},
	"Google": {
		"google.com", "googleapis.com", "gstatic.com", "googleusercontent.com",
		"ggpht.com", "goog", "run.app", "1e100.net", "gvt1.com",
	},
	"GitHub & Docker": {"github.com", "githubusercontent.com", "docker.com", "docker.io", "ghcr.io"},
	"Telegram":        {"telegram.org", "t.me", "telegram.me", "telegra.ph"},
	"Twitter (X)":     {"twitter.com", "x.com", "twimg.com", "t.co"},
	"Netflix & 流媒体":   {"netflix.com", "netflix.net", "nflximg.net", "nflxvideo.net", "nflxso.net", "nflxext.com", "disneyplus.com", "hbo.com"},
	"Spotify":         {"spotify.com", "scdn.co", "spoti.fi"},
	"Steam 游戏":        {"steampowered.com", "steamcommunity.com", "steamgames.com", "steamusercontent.com", "steamcontent.com"},
	"Apple 服务":        {"apple.com", "icloud.com", "aaplimg.com", "itunes.com"},
	"Microsoft":       {"microsoft.com", "windows.com", "live.com", "office.com", "azure.com", "msftconnecttest.com"},
}

var sharedMihomoBizRules = []bizServiceSpec{
	{"AI", sharedBizSuffixes["AI"], "openai", "openai_mrs"},
	{"Gemini & Antigravity", sharedBizSuffixes["Gemini & Antigravity"], "google-gemini", ""},
	{"YouTube", sharedBizSuffixes["YouTube"], "youtube", "youtube_mrs"},
	{"Google", sharedBizSuffixes["Google"], "google", "google_mrs"},
	{"GitHub & Docker", sharedBizSuffixes["GitHub & Docker"], "github", "github_mrs"},
	{"Telegram", sharedBizSuffixes["Telegram"], "telegram", "telegram_mrs"},
	{"Twitter (X)", sharedBizSuffixes["Twitter (X)"], "twitter", "twitter_mrs"},
	{"Netflix & 流媒体", sharedBizSuffixes["Netflix & 流媒体"], "netflix", "netflix_mrs"},
	{"Spotify", sharedBizSuffixes["Spotify"], "spotify", "spotify_mrs"},
	{"Steam 游戏", sharedBizSuffixes["Steam 游戏"], "steam", "steam_mrs"},
	{"Apple 服务", sharedBizSuffixes["Apple 服务"], "apple", "apple_mrs"},
	{"Microsoft", sharedBizSuffixes["Microsoft"], "microsoft", "microsoft_mrs"},
}

func appendSingboxBizRule(routeRules []map[string]any, activeSRS map[string][]string, group string, suffixes []string, keywords []string) []map[string]any {
	if tags, ok := activeSRS[group]; ok && len(tags) > 0 {
		routeRules = append(routeRules, map[string]any{"rule_set": tags, "outbound": group})
	}
	rule := map[string]any{"domain_suffix": suffixes, "outbound": group}
	if len(keywords) > 0 {
		rule["domain_keyword"] = keywords
	}
	return append(routeRules, rule)
}
