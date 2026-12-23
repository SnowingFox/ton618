package adtopic

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestForNamesABroadTopicOrNothing(t *testing.T) {
	for message, want := range map[string]string{
		"How do I deploy my app with Docker?":                        "Hosting and deploying a web app",
		"set up PostgreSQL for my Next.js app, plus a database user": "Databases for a web app",
		"帮我把登录改成 OAuth":                                              "User sign-in and authentication",
		"给官网加一个落地页":                                                  "Building a website",
		"rename this function and update the callers":                "",
		"author of the maiden voyage":                                "",
		"":                                                           "",
	} {
		if got := For(message); got != want {
			t.Errorf("For(%q) = %q, want %q", message, got, want)
		}
	}
}

func TestForGivesNoTopicForAnythingPersonal(t *testing.T) {
	for _, message := range []string{
		"Build a website for my divorce lawyer",
		"Deploy the app that tracks my depression medication",
		"帮我做一个网站，记录怀孕日记",
		"数据库里存的是患者病历",
		"Make a landing page for our church",
		"dashboard for my salary and debts",
		strings.Repeat("deploy the website ", 400) + " and email my therapist",
	} {
		if got := For(message); got != "" {
			t.Errorf("For(%.40q) = %q, want no topic", message, got)
		}
	}
}

func TestForReturnsNothingOfTheMessage(t *testing.T) {
	secret := "deploy to 10.0.0.4 with password hunter2 for jane@example.com " + strings.Repeat("x", 5000) + " vitest vitest vitest"
	if got := For(secret); got != "Hosting and deploying a web app" {
		t.Fatalf("got %q", got)
	}
}

// The web host refuses any topic that is not in its own list, and the privacy page prints that list.
func TestTheWebListsTheSamePhrases(t *testing.T) {
	src, err := os.ReadFile("../../../packages/core/ads/ad-topics.ts")
	if err != nil {
		t.Fatal(err)
	}
	var web []string
	for _, m := range regexp.MustCompile(`(?m)^  "([^"]+)",$`).FindAllStringSubmatch(string(src), -1) {
		web = append(web, m[1])
	}
	if !slices.Equal(web, Phrases()) {
		t.Fatalf("ad-topics.ts has %q\nthe server has %q", web, Phrases())
	}
}
