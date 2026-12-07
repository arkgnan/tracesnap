package community

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

const DefaultGitHubRepo = "arkgnan/tracesnap"

var (
	roadmapMu    sync.Mutex
	cachedRepo   string
	cachedETag   string
	cachedItems  []RoadmapItem
)

type RoadmapItem struct {
	ID                string `json:"id"`
	VersionGroup      string `json:"versionGroup"`
	Title             string `json:"title"`
	Desc              string `json:"desc"`
	Status            string `json:"status"`
	BaseVotes         int    `json:"baseVotes"`
	GitHubIssueNumber int    `json:"githubIssueNumber"`
	GitHubURL         string `json:"githubUrl"`
	FromGitHub        bool   `json:"fromGithub"`
}

type ghIssue struct {
	Number      int       `json:"number"`
	Title       string    `json:"title"`
	Body        string    `json:"body"`
	HTMLURL     string    `json:"html_url"`
	State       string    `json:"state"`
	PullRequest *struct{} `json:"pull_request,omitempty"`
	Labels      []struct {
		Name string `json:"name"`
	} `json:"labels"`
	Reactions struct {
		PlusOne int `json:"+1"`
	} `json:"reactions"`
}

// FetchGitHubRoadmap fetches issues labeled "roadmap" from the public GitHub REST API.
func FetchGitHubRoadmap(repo string) ([]RoadmapItem, error) {
	if strings.TrimSpace(repo) == "" {
		repo = DefaultGitHubRepo
	}

	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()

	url := fmt.Sprintf("https://api.github.com/repos/%s/issues?labels=roadmap&state=all&per_page=50", repo)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "TraceSnap-Desktop/1.0")

	roadmapMu.Lock()
	if cachedRepo == repo && cachedETag != "" && len(cachedItems) > 0 {
		req.Header.Set("If-None-Match", cachedETag)
	}
	roadmapMu.Unlock()

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotModified {
		roadmapMu.Lock()
		itemsCopy := make([]RoadmapItem, len(cachedItems))
		copy(itemsCopy, cachedItems)
		roadmapMu.Unlock()
		return itemsCopy, nil
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("github api status: %d", resp.StatusCode)
	}

	var issues []ghIssue
	if err := json.NewDecoder(resp.Body).Decode(&issues); err != nil {
		return nil, err
	}

	items := classifyAndSortRoadmap(issues)

	if etag := resp.Header.Get("ETag"); etag != "" {
		roadmapMu.Lock()
		cachedRepo = repo
		cachedETag = etag
		cachedItems = make([]RoadmapItem, len(items))
		copy(cachedItems, items)
		roadmapMu.Unlock()
	}

	return items, nil
}

func classifyAndSortRoadmap(issues []ghIssue) []RoadmapItem {
	items := make([]RoadmapItem, 0, len(issues))
	for _, iss := range issues {
		if iss.PullRequest != nil {
			continue
		}

		verGroup := "up-next"
		status := "Up Next"

		for _, lbl := range iss.Labels {
			name := strings.ToLower(strings.TrimSpace(lbl.Name))
			switch {
			case name == "planned" || strings.Contains(name, "planned") || strings.Contains(name, "1.2"):
				verGroup = "planned"
				status = "Planned"
			case name == "up next" || name == "up-next" || strings.Contains(name, "up next") || strings.Contains(name, "1.1"):
				verGroup = "up-next"
				status = "Up Next"
			}
		}

		if iss.State == "closed" {
			status = "Completed"
		}

		cleanTitle := strings.TrimSpace(strings.TrimPrefix(iss.Title, "[Feature Request]"))
		desc := strings.TrimSpace(iss.Body)
		if runes := []rune(desc); len(runes) > 220 {
			desc = string(runes[:217]) + "..."
		}

		items = append(items, RoadmapItem{
			ID:                fmt.Sprintf("gh-%d", iss.Number),
			VersionGroup:      verGroup,
			Title:             cleanTitle,
			Desc:              desc,
			Status:            status,
			BaseVotes:         iss.Reactions.PlusOne,
			GitHubIssueNumber: iss.Number,
			GitHubURL:         iss.HTMLURL,
			FromGitHub:        true,
		})
	}

	sort.Slice(items, func(i, j int) bool {
		if items[i].BaseVotes != items[j].BaseVotes {
			return items[i].BaseVotes > items[j].BaseVotes
		}
		return items[i].GitHubIssueNumber < items[j].GitHubIssueNumber
	})

	return items
}
