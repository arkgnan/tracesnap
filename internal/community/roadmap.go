package community

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

const DefaultGitHubRepo = "tracesnap/tracesnap"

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
	Number  int    `json:"number"`
	Title   string `json:"title"`
	Body    string `json:"body"`
	HTMLURL string `json:"html_url"`
	State   string `json:"state"`
	Labels  []struct {
		Name string `json:"name"`
	} `json:"labels"`
	Reactions struct {
		PlusOne int `json:"+1"`
	} `json:"reactions"`
}

// FetchGitHubRoadmap mengambil daftar issue berlabel "roadmap" dari GitHub REST API publik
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

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("github api status: %d", resp.StatusCode)
	}

	var issues []ghIssue
	if err := json.NewDecoder(resp.Body).Decode(&issues); err != nil {
		return nil, err
	}

	items := make([]RoadmapItem, 0, len(issues))
	for _, iss := range issues {
		verGroup := "v1.1+"
		status := "Prioritas Terdekat"
		if iss.State == "closed" {
			status = "Selesai"
		}

		for _, lbl := range iss.Labels {
			name := strings.ToLower(lbl.Name)
			if strings.Contains(name, "1.2") {
				verGroup = "v1.2+"
				if iss.State != "closed" {
					status = "Terencana"
				}
			}
		}

		cleanTitle := strings.TrimSpace(strings.TrimPrefix(iss.Title, "[Feature Request]"))
		desc := strings.TrimSpace(iss.Body)
		if len(desc) > 220 {
			desc = desc[:217] + "..."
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

	return items, nil
}
