// Git prompts example: load a prompt from a Git repo (remoteregistry/git) and call Gemini.
// Run from this directory: go run .
// Requires GEMINI_MODEL and GEMINI_API_KEY. Uses a temporary local git repo for demo; set GIT_REPO_URL to use your own repo.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"

	"google.golang.org/genai"

	"github.com/skosovsky/prompty"
	"github.com/skosovsky/prompty/adapter"
	geminiadapter "github.com/skosovsky/prompty/adapter/gemini"
	"github.com/skosovsky/prompty/internal/fixturegit"
	"github.com/skosovsky/prompty/parser/yaml"
	"github.com/skosovsky/prompty/remoteregistry"
	"github.com/skosovsky/prompty/remoteregistry/git"
)

func setupTempRepo(ctx context.Context, dir string) error {
	manifest := []byte(`id: demo
version: "1"
messages:
  - role: system
    content: "You answer briefly. Topic: {{ .Input.topic }}."
  - role: user
    content: "{{ .Input.question }}"
`)
	if err := os.WriteFile(filepath.Join(dir, "demo.yaml"), manifest, 0600); err != nil {
		return fmt.Errorf("WriteFile: %w", err)
	}
	const (
		commitSign = "commit.gpgSign=false"
		tagSign    = "tag.gpgSign=false"
		pushSign   = "push.gpgSign=false"
		noHooks    = "core.hooksPath=/dev/null"
	)
	for _, cmd := range []*exec.Cmd{
		exec.CommandContext(ctx, "git", "-c", commitSign, "-c", tagSign, "-c", pushSign, "-c", noHooks, "init", "-b", "main"),
		exec.CommandContext(ctx, "git", "-c", commitSign, "-c", tagSign, "-c", pushSign, "-c", noHooks, "add", "."),
		exec.CommandContext(ctx, "git", "-c", commitSign, "-c", tagSign, "-c", pushSign, "-c", noHooks, "commit", "--no-gpg-sign", "-m", "init"),
	} {
		cmd.Dir = dir
		cmd.Env = append(
			fixturegit.Env(),
			"GIT_AUTHOR_NAME=test",
			"GIT_AUTHOR_EMAIL=test@test",
			"GIT_COMMITTER_NAME=test",
			"GIT_COMMITTER_EMAIL=test@test",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("%s: %w %s", cmd.String(), err, out)
		}
	}
	return nil
}

func run() error {
	ctx := context.Background()
	repoURL := os.Getenv("GIT_REPO_URL")
	var options []git.Option
	if repoURL == "" {
		dir, err := os.MkdirTemp("", "prompty-git-prompts-*")
		if err != nil {
			return err
		}
		defer func() { _ = os.RemoveAll(dir) }()
		err = setupTempRepo(ctx, dir)
		if err != nil {
			return fmt.Errorf("setupTempRepo: %w", err)
		}
		repoURL = "file://" + dir
		// The demo already owns this checkout. Open it directly so no
		// upload-pack subprocess inherits the caller's Git environment.
		options = append(options, git.WithCloneDir(dir))
	}
	fetcher, err := git.NewFetcher(repoURL, options...)
	if err != nil {
		return fmt.Errorf("NewFetcher: %w", err)
	}
	defer func() { _ = fetcher.Close() }()

	reg, err := remoteregistry.New(fetcher, remoteregistry.WithParser(yaml.New()))
	if err != nil {
		return fmt.Errorf("remoteregistry.New: %w", err)
	}
	planInput, err := prompty.PlanInputFrom(struct {
		Topic    string `prompt:"topic"`
		Question string `prompt:"question"`
	}{Topic: "math", Question: "What is 3+3?"})
	if err != nil {
		return fmt.Errorf("registry plan input: %w", err)
	}
	plan, err := reg.Plan(ctx, "demo", planInput)
	if err != nil {
		return fmt.Errorf("plan: %w", err)
	}
	exec, err := plan.Execute(ctx)
	if err != nil {
		return fmt.Errorf("execute: %w", err)
	}

	if os.Getenv("GEMINI_API_KEY") == "" {
		return errors.New("GEMINI_API_KEY is not set")
	}
	const endpoint = "https://generativelanguage.googleapis.com"
	genaiClient, err := genai.NewClient(
		ctx,
		&genai.ClientConfig{Backend: genai.BackendGeminiAPI, APIKey: os.Getenv("GEMINI_API_KEY"),
			HTTPOptions: genai.HTTPOptions{BaseURL: endpoint}},
	)
	if err != nil {
		return fmt.Errorf("genai NewClient: %w", err)
	}
	adp := geminiadapter.New(
		geminiadapter.WithModel(os.Getenv("GEMINI_MODEL")),
		geminiadapter.WithClient(genaiClient),
		geminiadapter.WithProfiles(endpoint),
	)
	client := adapter.NewClient(adp)
	text, err := prompty.ExecuteAsText(ctx, client, exec)
	if err != nil {
		return fmt.Errorf("execute as text: %w", err)
	}
	fmt.Println(text)
	return nil
}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}
