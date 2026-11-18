package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/srthk29/git-changelog/github"

	"github.com/firebase/genkit/go/genkit"
	"github.com/firebase/genkit/go/plugins/googlegenai"
)

func main() {
	ctx := context.Background()

	// Listen for termination signals (Ctrl+C / SIGTERM) to exit cleanly at any point
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sigChan
		fmt.Println("\nOperation cancelled.")
		exitFunc(130)
	}()

	input := ParseCLIFlagsOrPrompt()

	primaryModel := ResolveGenkitModel(input.Model)

	// Initialize Genkit and workflow flow after gathering/validating inputs
	g := genkit.Init(ctx,
		genkit.WithPlugins(&googlegenai.GoogleAI{}),
		genkit.WithDefaultModel(primaryModel),
	)

	// Initialize GitHub remote, local, and GitHub CLI repositories with audit cache store
	cacheStore := github.NewFileAuditStore(input.CacheDir, input.NoCache)
	remoteRepo := github.NewRepository(github.WithCacheStore(cacheStore))
	localRepo := github.NewLocalRepository()
	ghRepo := github.NewGHCLIRepository(github.WithGHCacheStore(cacheStore))
	summarizeCommitsFlow := DefineSummarizeCommitsFlow(g, remoteRepo,
		WithLocalRepository(localRepo),
		WithGHRepository(ghRepo),
		WithProgressReporter(NewSpinner()),
	)

	result, err := summarizeCommitsFlow.Run(ctx, input)
	if err != nil {
		log.Fatalf("Workflow error: %v", err)
	}

	PrintWorkflowResult(result)
}
