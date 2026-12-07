package dork

import (
	"errors"
	"fmt"
	"strings"
)

// Entry 是一条下发出去的模板：Query 已按 target 渲染成可执行语句。
type Entry struct {
	ID      string  `json:"id"`
	Channel Channel `json:"channel"`
	Query   string  `json:"query"`
	// Operators 是这条查询依赖的搜索算子：后端不支持其中任何一个时，结果不能按
	// "查过了、没有"来读。
	Operators []Operator `json:"operators"`
	Note      string     `json:"note"`
}

// GroupView 是一个分组的下发形态。空分组不会出现在结果里。
type GroupView struct {
	Group     Group   `json:"group"`
	Title     string  `json:"title"`
	Purpose   string  `json:"purpose"`
	Templates []Entry `json:"templates"`
}

// Listing 是一次语料下发的完整结果。
type Listing struct {
	// Target 是渲染用的目标；为空表示这次只下发模板原文。
	Target string `json:"target,omitempty"`
	// Channel 是本次下发的通道过滤，"both" 表示两条通道都在。
	Channel string      `json:"channel"`
	Groups  []GroupView `json:"groups"`
	Total   int         `json:"total"`
	// HowToRun 固定说明这次下发的用法与边界，调用方读一遍就知道该拿它做什么、
	// 不该指望什么。
	HowToRun []string `json:"how_to_run"`
	// Caveat 是结果的不确定性声明：语料是我们给的，执行与结果是调用方自己的。
	Caveat string `json:"caveat"`
}

// ChannelBoth 是"两条通道都要"的通道取值。
const ChannelBoth = "both"

// TemplateCaveat 说明这些模板能做什么、不能做什么。它必须跟着语料一起下发，
// 否则调用方会把"我们给了 dork"读成"我们搜过了"。
const TemplateCaveat = "These templates were written by this project; the public lists (GHDB / Exploit-DB, GitDorker alldorks.txt) were NOT copied into the repository because their licence was not verified - the links are in docs/USAGE_GUIDE.md if you want them. This service never sends a search request and never contacts a search engine: run these queries with your own search capability, then feed the hits back with record_search_evidence. Every entry declares the search operators it depends on in 'operators'; operator support differs per backend, and the channel this project ships with is measured in docs/WEBSEARCH_OPERATORS.md. A backend that does not implement an operator may ignore it (returning loose keyword matches) or reject the query outright (returning nothing), and neither case is reported as an error - so an empty result never means 'it does not exist'. Treat every miss as inconclusive, and prefer the targeted group once you hold a concrete host, URL or certificate name."

// HowToRun 是固定的使用说明。它只讲流程，不讲具体目标。
func HowToRun() []string {
	return []string{
		"Pick the groups you need (or all of them), call this tool with a target, and run each returned query with your own search capability - a websearch tool in the calling agent, or a search MCP you installed.",
		"Render the targeted group with a concrete asset you already found - a hostname, a URL, a certificate name - and not with a brand or company name: a generic term pulls back unrelated same-name sites, a specific host does not. The site:-based entries want a bare host; the quoted ones also take a host plus path.",
		"Read the operators field before trusting a miss: if the backend ignores one of the declared operators, the query silently became something looser and found nothing for a different reason than the one you asked about.",
		"The server does not run any of these queries and receives no raw response; it cannot tell you how many results exist, so nothing here is reproducible.",
		"Feed every hit back with record_search_evidence, including the query that produced it and when you saw it: that is what makes the lead traceable and de-duplicated.",
		"GitHub-channel queries need an authenticated GitHub code search and only cover the default branch of files under 384 KB; see the GitHub tools for the full limits.",
	}
}

// Filter 按分组与通道筛模板。groups 为空表示全部分组；channel 为空或 "both"
// 表示两条通道都要。
func Filter(templates []Template, groups []string, channel string) ([]Template, error) {
	wanted := make(map[Group]bool, len(groups))
	for _, raw := range groups {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		group, err := ParseGroup(raw)
		if err != nil {
			return nil, err
		}
		wanted[group] = true
	}
	selected, err := ParseChannel(channel)
	if err != nil {
		return nil, err
	}
	filtered := make([]Template, 0, len(templates))
	for _, template := range templates {
		if len(wanted) > 0 && !wanted[template.Group] {
			continue
		}
		if selected != "" && template.Channel != selected {
			continue
		}
		filtered = append(filtered, template)
	}
	return filtered, nil
}

// ParseChannel 把调用方给的通道值归一。空、"both"、"any" 都表示不过滤，返回空串。
func ParseChannel(raw string) (Channel, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", ChannelBoth, "any":
		return "", nil
	case string(ChannelWeb):
		return ChannelWeb, nil
	case string(ChannelGitHub):
		return ChannelGitHub, nil
	default:
		return "", fmt.Errorf("unknown channel %q: use web, github or both", raw)
	}
}

// Render 把模板里的占位符换成 target。
func Render(template Template, target string) (string, error) {
	trimmed, err := sanitizeTarget(target)
	if err != nil {
		return "", err
	}
	return strings.ReplaceAll(template.Query, Placeholder, trimmed), nil
}

// sanitizeTarget 挡掉会把查询语句拆坏、或往语句里注入别的东西的输入。
func sanitizeTarget(target string) (string, error) {
	trimmed := strings.TrimSpace(target)
	if trimmed == "" {
		return "", errors.New("target is empty: without a target there is no runnable query")
	}
	if strings.ContainsAny(trimmed, "\"'`\n\r\t{}") {
		return "", fmt.Errorf("target %q contains a quote, newline, tab or brace: those characters break the query apart; pass a domain, or an organisation/user name", target)
	}
	return trimmed, nil
}

// BuildListing 把已经筛好的模板组装成分组下发结果。target 为空时只给模板原文。
// 过滤是调用方的事（Filter），这里只负责分组与渲染——两件事分开，测试与复用都简单。
func BuildListing(filtered []Template, target, channel string) (Listing, error) {
	normalizedChannel := ChannelBoth
	if selected, err := ParseChannel(channel); err == nil && selected != "" {
		normalizedChannel = string(selected)
	}

	byGroup := make(map[Group][]Entry, len(groupOrder))
	for _, template := range filtered {
		query := template.Query
		if strings.TrimSpace(target) != "" {
			rendered, err := Render(template, target)
			if err != nil {
				return Listing{}, err
			}
			query = rendered
		}
		byGroup[template.Group] = append(byGroup[template.Group], Entry{
			ID:        template.ID,
			Channel:   template.Channel,
			Query:     query,
			Operators: template.Operators,
			Note:      template.Note,
		})
	}

	groups := make([]GroupView, 0, len(groupOrder))
	for _, group := range groupOrder {
		entries := byGroup[group]
		if len(entries) == 0 {
			continue
		}
		groups = append(groups, GroupView{
			Group:     group,
			Title:     GroupTitle(group),
			Purpose:   GroupPurpose(group),
			Templates: entries,
		})
	}
	return Listing{
		Target:   strings.TrimSpace(target),
		Channel:  normalizedChannel,
		Groups:   groups,
		Total:    len(filtered),
		HowToRun: HowToRun(),
		Caveat:   TemplateCaveat,
	}, nil
}
