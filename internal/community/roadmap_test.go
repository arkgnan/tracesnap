package community

import "testing"

func mkTestIssue(num int, state string, votes int, labels ...string) ghIssue {
	var iss ghIssue
	iss.Number = num
	iss.Title = "Issue"
	iss.State = state
	iss.Reactions.PlusOne = votes
	for _, l := range labels {
		iss.Labels = append(iss.Labels, struct {
			Name string `json:"name"`
		}{Name: l})
	}
	return iss
}

func TestClassifyAndSortRoadmap(t *testing.T) {
	pr := mkTestIssue(99, "open", 50, "roadmap", "up next")
	pr.PullRequest = &struct{}{}

	issues := []ghIssue{
		mkTestIssue(1, "open", 2, "roadmap", "up next"),
		mkTestIssue(2, "open", 10, "roadmap", "1.1"),
		mkTestIssue(4, "open", 5, "roadmap", "planned"),
		mkTestIssue(5, "open", 8, "roadmap", "1.2"),
		mkTestIssue(6, "closed", 5, "roadmap", "Up Next"),
		pr,
	}

	got := classifyAndSortRoadmap(issues)
	if len(got) != 5 {
		t.Fatalf("len=%d want 5 (PR should be skipped)", len(got))
	}

	// Expected vote descending order: #2 (10), #5 (8), #4 (5), #6 (5, closed), #1 (2)
	wantOrder := []int{2, 5, 4, 6, 1}
	for i, wantNum := range wantOrder {
		if got[i].GitHubIssueNumber != wantNum {
			t.Fatalf("idx %d issue=%d want %d", i, got[i].GitHubIssueNumber, wantNum)
		}
	}

	byNum := map[int]RoadmapItem{}
	for _, it := range got {
		byNum[it.GitHubIssueNumber] = it
	}

	if byNum[1].VersionGroup != "up-next" || byNum[1].Status != "Up Next" {
		t.Fatalf("#1 got group=%q status=%q", byNum[1].VersionGroup, byNum[1].Status)
	}
	if byNum[2].VersionGroup != "up-next" || byNum[2].Status != "Up Next" {
		t.Fatalf("#2 legacy 1.1 got group=%q status=%q", byNum[2].VersionGroup, byNum[2].Status)
	}
	if byNum[4].VersionGroup != "planned" || byNum[4].Status != "Planned" {
		t.Fatalf("#4 got group=%q status=%q", byNum[4].VersionGroup, byNum[4].Status)
	}
	if byNum[5].VersionGroup != "planned" || byNum[5].Status != "Planned" {
		t.Fatalf("#5 legacy 1.2 got group=%q status=%q", byNum[5].VersionGroup, byNum[5].Status)
	}
	if byNum[6].VersionGroup != "up-next" || byNum[6].Status != "Completed" {
		t.Fatalf("#6 closed got group=%q status=%q", byNum[6].VersionGroup, byNum[6].Status)
	}
}
