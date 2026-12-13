package config

import (
	"fmt"
	"slices"
	"strings"

	"golang.org/x/net/publicsuffix"
)

// AppCatalog is a snapshot shared by the picker and TUN rule builder.
// Plain entries match a suffix. A full: entry matches only that hostname.
type AppCatalog map[string][]string

func (c AppCatalog) Domains(name string) []string {
	if hosts := c[name]; len(hosts) > 0 {
		return slices.Clone(hosts)
	}
	return AppDomains(name)
}

// Only import product-specific lists. A missing list never expands into a
// parent category such as google, microsoft, meta or amazon.
var catalogSources = map[string]string{
	"YouTube": "youtube", "Gemini": "google-deepmind", "ChatGPT": "openai", "Claude": "anthropic",
	"Discord": "discord", "Telegram": "telegram", "Perplexity": "perplexity", "Grok": "xai",
	"DeepSeek": "deepseek", "Cursor": "cursor", "Hugging Face": "huggingface", "Google Play": "google-play",
	"WhatsApp": "whatsapp", "Signal": "signal", "Slack": "slack", "Zoom": "zoom",
	"Instagram": "instagram", "Facebook": "facebook", "Messenger": "messenger", "Threads": "threads",
	"X (Twitter)": "twitter", "Reddit": "reddit", "Bluesky": "bluesky", "LinkedIn": "linkedin",
	"Pinterest": "pinterest", "TikTok": "tiktok", "VK": "vk", "Twitch": "twitch", "Netflix": "netflix",
	"Spotify": "spotify", "SoundCloud": "soundcloud", "Apple Music": "apple-music", "Vimeo": "vimeo",
	"Steam": "steam", "Epic Games": "epicgames", "Roblox": "roblox", "GOG": "gog",
	"GitHub": "github", "GitLab": "gitlab", "npm": "npmjs", "Notion": "notion", "Figma": "figma",
	"Dropbox": "dropbox", "DuckDuckGo": "duckduckgo",
}

func CatalogSources() map[string]string {
	result := make(map[string]string, len(catalogSources))
	for name, file := range catalogSources {
		result[file] = name
	}
	return result
}

// ParseAppCatalog validates the complete snapshot before publishing any part
// of it. Keep core endpoints, but replace the bundled regional YouTube list
// and previously fetched additions so withdrawn entries disappear.
func ParseAppCatalog(files map[string]string) (AppCatalog, error) {
	out := AppCatalog{}
	for name := range catalogSources {
		base := serviceDomains[name]
		if name == "YouTube" {
			base = []string{"youtube.com", "youtu.be", "googlevideo.com", "ytimg.com", "youtubei.googleapis.com", "youtube.googleapis.com", "yt3.ggpht.com", "yt4.ggpht.com", "yt3.googleusercontent.com"}
		}
		hosts := slices.Clone(base)
		seen := map[string]bool{}
		for line := range strings.SplitSeq(files[name], "\n") {
			line, _, _ = strings.Cut(line, "#")
			fields := strings.Fields(line)
			if len(fields) == 0 || slices.Contains(fields, "@ads") || slices.Contains(fields, "@telemetry") {
				continue
			}
			value := fields[0]
			// Never import regexes, keywords, includes or arbitrary Xray rules.
			host, exact := strings.CutPrefix(value, "full:")
			host = strings.TrimPrefix(host, "domain:")
			if strings.Contains(host, ":") || !strings.Contains(host, ".") {
				continue
			}
			domain, err := AppDomain(host)
			if err != nil {
				return nil, fmt.Errorf("invalid hostname in %s", name)
			}
			if !catalogHostAllowed(name, domain) {
				continue
			}
			value = domain
			if exact {
				value = "full:" + domain
			}
			if !seen[value] && !slices.Contains(base, domain) {
				hosts = append(hosts, value)
			}
			seen[value] = true
		}
		if !seen[base[0]] || name == "YouTube" && (!seen["googlevideo.com"] || !seen["ytimg.com"] || len(hosts) < 100) {
			return nil, fmt.Errorf("missing or incomplete %s domain list", name)
		}
		slices.Sort(hosts[len(base):])
		out[name] = hosts
	}
	return out, nil
}

func catalogHostAllowed(name, host string) bool {
	if _, err := publicsuffix.EffectiveTLDPlusOne(host); err != nil && !slices.Contains(serviceDomains[name], host) {
		return false
	}
	switch host {
	case "google.com", "googleapis.com", "accounts.google.com", "www.google.com", "googleusercontent.com", "ggpht.com", "ggpht.cn", "gstatic.com", "google.cn", "googlevideo.cn", "google-analytics.com", "cloudfront.net", "amazonaws.com":
		return false
	}
	// The DeepMind source also contains other products such as NotebookLM,
	// Antigravity and Jules. Do not steal their connections from CLI rules.
	if name == "Gemini" && !strings.Contains(host, "gemini") && !strings.Contains(host, "aistudio") && !strings.Contains(host, "alkali") && !strings.Contains(host, "generativelanguage") {
		return false
	}
	for other, hosts := range serviceDomains {
		if other == name {
			continue
		}
		for _, reserved := range hosts {
			if host == reserved || strings.HasSuffix(host, "."+reserved) || strings.HasSuffix(reserved, "."+host) {
				return false
			}
		}
	}
	return true
}
