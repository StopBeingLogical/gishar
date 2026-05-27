package main

import (
	"context"
	"flag"
	"fmt"
	"gishar/internal/llm"
	"gishar/internal/orchestrator"
	"gishar/internal/server"
	"log"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/joho/godotenv"
)

func main() {
	// Load environment variables from .env
	if err := godotenv.Load(); err != nil {
		log.Println("Note: No .env file found, using system environment variables")
	}

	port := flag.String("port", "8085", "Server port")
	outputDir := flag.String("output", "", "Directory for output files")
	useMock := flag.Bool("mock", false, "Use mock providers for testing")
	localOnly := flag.Bool("local-only", false, "Disable all paid cloud API routes")

	flag.Parse()

	// Ensure absolute output path
	home, _ := os.UserHomeDir()
	defaultOutputDir := filepath.Join(home, "Nextcloud/Mneme/code/gishar/output")
	finalOutputDir := *outputDir
	if finalOutputDir == "" {
		finalOutputDir = defaultOutputDir
	}
	absOutputDir, _ := filepath.Abs(finalOutputDir)

	// HTTP client with timeout for better reliability
	httpClient := &http.Client{
		Timeout: 5 * time.Minute,
	}
	http.DefaultClient = httpClient

	// Initialize LLM Client
	providers := []llm.Provider{}

	// Local Node 1: High-performance (GPU) - Using faster 9B model
	kratosURL := os.Getenv("KRATOS_URL")
	if kratosURL == "" {
		kratosURL = "http://192.168.3.138:8080/v1"
	}
	providers = append(providers, llm.NewOpenAIProvider(kratosURL, "no-key", "Qwen3.5-9B-Q8_0.gguf", true, "kratos"))

	// Local Node 2: Adversarial/Validation (CPU) - Using faster 8B model
	ergasterURL := os.Getenv("ERGASTER_URL")
	if ergasterURL == "" {
		ergasterURL = "http://192.168.3.143:8080/v1"
	}
	providers = append(providers, llm.NewOpenAIProvider(ergasterURL, "no-key", "DeepSeek-R1-Distill-Llama-8B-Q8_0.gguf", true, "ergaster"))

	// Preheat local nodes to trigger llama-swap loading
	for _, p := range providers {
		go p.Preheat(context.Background())
	}

	// OpenRouter Dynamic Free Tier
	if key := os.Getenv("OPENROUTER_API_KEY"); key != "" {
		freeModels, err := llm.DiscoverFreeModels()
		if err != nil {
			log.Printf("Warning: Failed to discover OpenRouter free models: %v", err)
			// Fallback to defaults
			providers = append(providers, llm.NewOpenRouterProvider(key, "google/gemma-2-9b-it:free"))
		} else {
			log.Printf("Discovered %d free OpenRouter models. Adding top variety.", len(freeModels))
			count := 0
			for _, m := range freeModels {
				providers = append(providers, llm.NewOpenRouterProvider(key, m.ID))
				count++
				if count >= 5 {
					break
				}
			}
		}
	}

	if *useMock {
		providers = append(providers, llm.NewMockProvider("A"), llm.NewMockProvider("B"), llm.NewMockProvider("C"))
	} else if !*localOnly {
		// Paid Cloud Routes
		if key := os.Getenv("ANTHROPIC_API_KEY"); key != "" {
			providers = append(providers, llm.NewAnthropicProvider(key, ""))
		}
		if key := os.Getenv("GOOGLE_API_KEY"); key != "" {
			providers = append(providers, llm.NewGeminiProvider(key, ""))
		}
		if key := os.Getenv("OPENAI_API_KEY"); key != "" {
			providers = append(providers, llm.NewOpenAIProvider("", key, "gpt-4o", false, "openai"))
		}
	}

	if len(providers) < 2 {
		log.Println("WARNING: Fewer than 2 LLM providers found. Quorum validation will be limited.")
	}

	client := llm.NewClient(providers...)
	orch := orchestrator.NewOrchestrator(client)

	runServer(*port, absOutputDir, orch)
}

func runServer(portStr string, outputDir string, orch *orchestrator.Orchestrator) {
	os.MkdirAll(outputDir, 0755)
	srv := server.NewServer(outputDir, orch)

	killProcessOnPort(portStr)

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)

	go func() {
		if err := srv.Start(portStr); err != nil && err != http.ErrServerClosed {
			log.Fatalf("Server error: %v", err)
		}
	}()

	log.Printf("GISHAR Design Factory active on http://localhost:%s. Press Ctrl+C to stop.", portStr)
	<-stop
	log.Println("Shutting down gallery server...")
}

func killProcessOnPort(port string) {
	cmd := exec.Command("sh", "-c", fmt.Sprintf("lsof -ti :%s | xargs kill -9", port))
	cmd.Run()
}
