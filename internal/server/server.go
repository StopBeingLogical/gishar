package server

import (
	"context"
	"encoding/json"
	"fmt"
	"gishar/internal/llm"
	"gishar/internal/models"
	"gishar/internal/orchestrator"
	"html/template"
	"log"
	"math/rand"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

var upgrader = websocket.Upgrader{
	CheckOrigin: func(r *http.Request) bool { return true },
}

type Server struct {
	dataDir      string
	orch         *orchestrator.Orchestrator
	clients      map[*websocket.Conn]bool
	mu           sync.Mutex
	activeCancel context.CancelFunc
	queue        []models.QueuedJob
	isProcessing bool
	queuePaused  bool
	activeJob    models.JobState // Tracks active job for UI persistence
}

func NewServer(dataDir string, orch *orchestrator.Orchestrator) *Server {
	srv := &Server{
		dataDir:     dataDir,
		orch:        orch,
		clients:     make(map[*websocket.Conn]bool),
		queue:       []models.QueuedJob{},
		queuePaused: true,
	}
	srv.loadQueue()
	return srv
}

func (s *Server) Start(port string) error {
	http.HandleFunc("/", s.handleIndex)
	http.HandleFunc("/job/state", s.handleJobState)
	http.HandleFunc("/batches", s.handleBatchesUnified) // Unified view
	http.HandleFunc("/batch/details/", s.handleBatchDetails)
	http.HandleFunc("/batch/controls/", s.handleBatchControls)
	http.HandleFunc("/batch/export/", s.handleBatchExport)
	http.HandleFunc("/generate", s.handleGenerate)
	http.HandleFunc("/cancel", s.handleCancel)
	http.HandleFunc("/requeue", s.handleRequeue)
	http.HandleFunc("/batch/delete", s.handleBatchDelete)
	http.HandleFunc("/queue/list", s.handleQueueList)
	http.HandleFunc("/queue/delete", s.handleQueueDelete)
	http.HandleFunc("/queue/move", s.handleQueueMove)
	http.HandleFunc("/queue/toggle", s.handleQueueToggle)
	http.HandleFunc("/ws", s.handleWS)
	http.Handle("/output/", http.StripPrefix("/output/", http.FileServer(http.Dir(s.dataDir))))

	fmt.Printf("GISHAR server starting on http://localhost:%s\n", port)
	return http.ListenAndServe(":"+port, nil)
}

func (s *Server) handleBatchExport(w http.ResponseWriter, r *http.Request) {
	batchID := strings.TrimPrefix(r.URL.Path, "/batch/export/")
	batch, err := s.loadBatch(batchID)
	if err != nil {
		http.Error(w, "Batch not found", http.StatusNotFound)
		return
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("# GISHAR Design Basis: %s\n\n", batch.Prompt))
	sb.WriteString(fmt.Sprintf("Generated: %s\n", batch.CreatedAt.Format(time.RFC1123)))
	sb.WriteString("## Criteria\n")
	for _, c := range batch.ValidationCriteria {
		sb.WriteString(fmt.Sprintf("- %s\n", c))
	}
	sb.WriteString("\n## Candidates\n")
	
	for i, res := range batch.Results {
		sb.WriteString(fmt.Sprintf("### Candidate #%d (Model: %s) - [%s]\n", i+1, res.GeneratorModel, res.ValidationStatus))
		sb.WriteString(fmt.Sprintf("#### Design Notes\n%s\n\n", res.DesignNotes))
		sb.WriteString("#### Validator Feedback\n")
		sb.WriteString(res.JustificationAnalysis + "\n")
		sb.WriteString("#### SVG Code\n")
		sb.WriteString("```xml\n" + res.SVG + "\n```\n\n")
	}

	w.Header().Set("Content-Type", "text/markdown")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=gishar_design_%s.md", batchID))
	fmt.Fprint(w, sb.String())
}

func (s *Server) handleQueueToggle(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.queuePaused = !s.queuePaused
	paused := s.queuePaused
	s.mu.Unlock()

	if !paused {
		go s.processQueue()
	}
	w.Header().Set("HX-Trigger", "queueUpdated")
	
	label := "PAUSE QUEUE"
	color := "#f07178"
	if paused {
		label = "START QUEUE PROCESSING"
		color = "#9ece6a"
	}
	fmt.Fprintf(w, `<button class="btn" style="background: %s; color: #1e2030;" hx-post="/queue/toggle" hx-swap="outerHTML">%s</button>`, color, label)
}

func (s *Server) handleCancel(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	if s.activeCancel != nil {
		s.activeCancel()
		s.activeCancel = nil
		s.mu.Unlock()
		fmt.Fprint(w, "Batch cancelled")
		return
	}
	s.mu.Unlock()
	fmt.Fprint(w, "No active batch to cancel")
}

func (s *Server) handleBatchDelete(w http.ResponseWriter, r *http.Request) {
	id := r.FormValue("id")
	if id == "" {
		http.Error(w, "ID required", http.StatusBadRequest)
		return
	}
	batchDir := filepath.Join(s.dataDir, id)
	err := os.RemoveAll(batchDir)
	if err != nil {
		log.Printf("Error deleting batch %s: %v", id, err)
		http.Error(w, "Failed to delete from disk", http.StatusInternalServerError)
		return
	}
	w.Header().Set("HX-Trigger", "archiveUpdated")
	fmt.Fprint(w, "<div style='color: #f07178; padding: 10px; text-align: center; font-weight: bold;'>BATCH DELETED</div><script>document.getElementById('selected-batch-actions').innerHTML = '<p style=\"color: #565f89; text-align: center; margin: 2rem 0;\">Click SELECT on a batch card below to manage results.</p>';</script>")
}

func (s *Server) handleRequeue(w http.ResponseWriter, r *http.Request) {
	id := r.FormValue("id")
	batch, err := s.loadBatch(id)
	if err != nil {
		http.Error(w, "Batch not found", http.StatusNotFound)
		return
	}

	job := models.QueuedJob{
		ID:        "job-" + strconv.FormatInt(time.Now().UnixNano(), 10),
		Prompt:    batch.Prompt,
		Count:     batch.Count,
		Criteria:  batch.ValidationCriteria,
		Status:    "Pending",
		CreatedAt: time.Now(),
	}

	s.mu.Lock()
	s.queue = append(s.queue, job)
	s.saveQueue()
	s.mu.Unlock()

	w.Header().Set("HX-Trigger", "queueUpdated")
	fmt.Fprint(w, "<div style='color: #9ece6a; padding: 10px; text-align: center; font-weight: bold;'>ADDED TO QUEUE</div>")
}

func (s *Server) handleQueueList(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	
	var pending []models.QueuedJob
	for _, job := range s.queue {
		if job.Status == "Pending" {
			pending = append(pending, job)
		}
	}
	
	data := struct {
		Jobs   []models.QueuedJob
		Paused bool
	}{
		Jobs:   pending,
		Paused: s.queuePaused,
	}
	
	tmpl := template.Must(template.New("queue").Parse(queueHTML))
	tmpl.Execute(w, data)
}

func (s *Server) handleQueueDelete(w http.ResponseWriter, r *http.Request) {
	id := r.FormValue("id")
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, job := range s.queue {
		if job.ID == id {
			s.queue = append(s.queue[:i], s.queue[i+1:]...)
			s.saveQueue()
			break
		}
	}
	w.Header().Set("HX-Trigger", "queueUpdated")
}

func (s *Server) handleQueueMove(w http.ResponseWriter, r *http.Request) {
	id := r.FormValue("id")
	dir := r.FormValue("dir")
	s.mu.Lock()
	defer s.mu.Unlock()

	idx := -1
	for i, job := range s.queue {
		if job.ID == id {
			idx = i
			break
		}
	}

	if idx == -1 {
		return
	}

	switch dir {
	case "top":
		job := s.queue[idx]
		s.queue = append(s.queue[:idx], s.queue[idx+1:]...)
		s.queue = append([]models.QueuedJob{job}, s.queue...)
		if s.activeCancel != nil {
			s.activeCancel()
		}
		// RESTART LOGIC
		s.queuePaused = false
		if !s.isProcessing {
			go s.processQueue()
		}
	case "up":
		if idx > 0 {
			s.queue[idx], s.queue[idx-1] = s.queue[idx-1], s.queue[idx]
		}
	case "down":
		if idx < len(s.queue)-1 {
			s.queue[idx], s.queue[idx+1] = s.queue[idx+1], s.queue[idx]
		}
	}
	s.saveQueue()
	w.Header().Set("HX-Trigger", "queueUpdated")
	
	if dir == "top" {
		fmt.Fprint(w, "Moved to top and starting...")
	}
}

func (s *Server) handleGenerate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	prompt := r.FormValue("prompt")
	count, _ := strconv.Atoi(r.FormValue("count"))
	criteria := r.FormValue("criteria")
	localOnly := r.FormValue("local_only") == "on"
	enablePaid := r.FormValue("enable_paid") == "on"
	serial := r.FormValue("serial") == "on"
	benchmark := r.FormValue("benchmark")

	if prompt == "" || count <= 0 {
		http.Error(w, "Invalid parameters", http.StatusBadRequest)
		return
	}

	job := models.QueuedJob{
		ID:                "job-" + strconv.FormatInt(time.Now().UnixNano(), 10),
		Prompt:            prompt,
		Count:             count,
		Criteria:          []string{criteria},
		LocalOnly:         localOnly || (benchmark != "" && benchmark != "openrouter_random"),
		EnablePaid:        enablePaid,
		Serial:            serial || (benchmark != "" && benchmark != "none"),
		BenchmarkProvider: benchmark,
		Status:            "Pending",
		CreatedAt:         time.Now(),
	}

	s.mu.Lock()
	s.queue = append(s.queue, job)
	s.saveQueue()
	s.mu.Unlock()

	w.Header().Set("HX-Trigger", "queueUpdated")
	fmt.Fprint(w, "Job added to queue")
}

func (s *Server) processQueue() {
	s.mu.Lock()
	if s.isProcessing {
		s.mu.Unlock()
		return
	}
	s.isProcessing = true
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		s.isProcessing = false
		s.mu.Unlock()
	}()

	for {
		s.mu.Lock()
		if s.queuePaused || len(s.queue) == 0 {
			s.mu.Unlock()
			break
		}
		job := s.queue[0]
		s.queue[0].Status = "Active"
		s.mu.Unlock()
		
		s.broadcast(models.OrchestratorEvent{Type: "PROGRESS", Message: "QUEUE_UPDATE", CandidateID: -1})
		s.runJob(job)

		s.mu.Lock()
		if len(s.queue) > 0 && s.queue[0].ID == job.ID {
			s.queue = s.queue[1:]
			s.saveQueue()
		}
		s.mu.Unlock()
		s.broadcast(models.OrchestratorEvent{Type: "PROGRESS", Message: "QUEUE_UPDATE", CandidateID: -1})
	}
}

func (s *Server) runJob(job models.QueuedJob) {
	if job.BenchmarkProvider != "" && job.BenchmarkProvider != "none" {
		s.setupBenchmarkProviders(job)
	} else {
		s.refreshProviders(job.LocalOnly, job.EnablePaid)
	}

	s.mu.Lock()
	ctx, cancel := context.WithCancel(context.Background())
	s.activeCancel = cancel
	s.activeJob = models.JobState{
		Active:      true,
		BatchID:     "batch-" + strconv.FormatInt(time.Now().UnixNano(), 10)[:8],
		Prompt:      job.Prompt,
		TargetCount: job.Count,
		Approved:    0,
		CandidateIdx: 0,
		StartedAt:   time.Now(),
	}
	s.saveJobState()
	s.mu.Unlock()

	events := make(chan models.OrchestratorEvent)
	done := make(chan bool)
	go func() {
		for event := range events {
			s.broadcast(event)
			// Update job state from events
			if event.Type == "SYSTEM" && strings.Contains(event.Message, "Progress:") {
				s.mu.Lock()
				s.activeJob.Approved = event.TotalApproved
				s.saveJobState()
				s.mu.Unlock()
			}
		}
		done <- true
	}()

	batch, err := s.orch.RunBatch(ctx, job.Prompt, job.Count, job.Criteria, events, job.Serial)
	close(events)
	<-done

	s.mu.Lock()
	s.activeJob.Active = false
	s.activeCancel = nil
	s.saveJobState()
	s.mu.Unlock()

	if err == nil && batch != nil {
		batchDir := filepath.Join(s.dataDir, batch.ID)
		os.MkdirAll(batchDir, 0755)
		for i, res := range batch.Results {
			svgPath := filepath.Join(batchDir, fmt.Sprintf("mockup_%d.svg", i))
			os.WriteFile(svgPath, []byte(res.SVG), 0644)
		}
		batchJSON, _ := json.MarshalIndent(batch, "", "  ")
		os.WriteFile(filepath.Join(batchDir, "batch.json"), batchJSON, 0644)
	}
}

func (s *Server) setupBenchmarkProviders(job models.QueuedJob) {
	newProviders := []llm.Provider{}
	switch job.BenchmarkProvider {
	case "kratos":
		kratosURL := os.Getenv("KRATOS_URL")
		if kratosURL == "" {
			kratosURL = "http://192.168.3.138:8080/v1"
		}
		newProviders = append(newProviders, llm.NewOpenAIProvider(kratosURL, "no-key", "Qwen3.5-9B-Q8_0.gguf", true, "kratos"))
	case "ergaster":
		ergasterURL := os.Getenv("ERGASTER_URL")
		if ergasterURL == "" {
			ergasterURL = "http://192.168.3.143:8080/v1"
		}
		newProviders = append(newProviders, llm.NewOpenAIProvider(ergasterURL, "no-key", "DeepSeek-R1-Distill-Llama-8B-Q8_0.gguf", true, "ergaster"))
	case "openrouter_random":
		apiKey := os.Getenv("OPENROUTER_API_KEY")
		if apiKey == "" {
			settings := s.loadSettings()
			apiKey = settings.OpenRouterKey
		}
		if apiKey != "" {
			freeModels, err := llm.DiscoverFreeModels()
			if err == nil && len(freeModels) > 0 {
				m := freeModels[rand.Intn(len(freeModels))]
				log.Printf("Benchmark: Selected random free model %s", m.ID)
				newProviders = append(newProviders, llm.NewOpenRouterProvider(apiKey, m.ID))
			}
		}
	}
	s.orch.SetProviders(newProviders)
}

func (s *Server) refreshProviders(localOnly bool, enablePaid bool) {
	newProviders := []llm.Provider{}

	// Add local providers (always enabled with defaults)
	kratosURL := os.Getenv("KRATOS_URL")
	if kratosURL == "" {
		kratosURL = "http://192.168.3.138:8080/v1"
	}
	p := llm.NewOpenAIProvider(kratosURL, "no-key", "Qwen3.5-9B-Q8_0.gguf", true, "kratos")
	newProviders = append(newProviders, p)
	go p.Preheat(context.Background())

	ergasterURL := os.Getenv("ERGASTER_URL")
	if ergasterURL == "" {
		ergasterURL = "http://192.168.3.143:8080/v1"
	}
	p2 := llm.NewOpenAIProvider(ergasterURL, "no-key", "DeepSeek-R1-Distill-Llama-8B-Q8_0.gguf", true, "ergaster")
	newProviders = append(newProviders, p2)
	go p2.Preheat(context.Background())

	apiKey := os.Getenv("OPENROUTER_API_KEY")
	if apiKey == "" {
		settings := s.loadSettings()
		apiKey = settings.OpenRouterKey
	}
	if apiKey != "" {
		freeModels, err := llm.DiscoverFreeModels()
		if err == nil {
			best := s.rankFreeModels(freeModels)
			for i, m := range best {
				newProviders = append(newProviders, llm.NewOpenRouterProvider(apiKey, m.ID))
				if i >= 5 {
					break
				}
			}
		}
	}
	if enablePaid {
		if key := os.Getenv("ANTHROPIC_API_KEY"); key != "" {
			newProviders = append(newProviders, llm.NewAnthropicProvider(key, ""))
		}
		if key := os.Getenv("GOOGLE_API_KEY"); key != "" {
			newProviders = append(newProviders, llm.NewGeminiProvider(key, ""))
		}
		if key := os.Getenv("OPENAI_API_KEY"); key != "" {
			newProviders = append(newProviders, llm.NewOpenAIProvider("", key, "gpt-4o", false, "openai"))
		}
	}
	s.orch.SetProviders(newProviders)
}

func (s *Server) saveQueue() {
	path := filepath.Join(s.dataDir, "../queue.json")
	data, _ := json.Marshal(s.queue)
	os.WriteFile(path, data, 0644)
}

func (s *Server) loadQueue() {
	path := filepath.Join(s.dataDir, "../queue.json")
	data, err := os.ReadFile(path)
	if err == nil {
		json.Unmarshal(data, &s.queue)
	}
}

func (s *Server) saveJobState() {
	path := filepath.Join(s.dataDir, "../job_state.json")
	data, _ := json.Marshal(s.activeJob)
	os.WriteFile(path, data, 0644)
}

func (s *Server) loadJobState() {
	path := filepath.Join(s.dataDir, "../job_state.json")
	data, err := os.ReadFile(path)
	if err == nil {
		json.Unmarshal(data, &s.activeJob)
	}
}

func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	s.mu.Lock()
	s.clients[conn] = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.clients, conn)
		s.mu.Unlock()
		conn.Close()
	}()
	for {
		if _, _, err := conn.ReadMessage(); err != nil {
			break
		}
	}
}

func (s *Server) broadcast(event models.OrchestratorEvent) {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, _ := json.Marshal(event)
	for client := range s.clients {
		if err := client.WriteMessage(websocket.TextMessage, data); err != nil {
			client.Close()
			delete(s.clients, client)
		}
	}
}

func (s *Server) rankFreeModels(models []llm.OpenRouterModel) []llm.OpenRouterModel {
	type scored struct {
		m     llm.OpenRouterModel
		score int
	}
	list := make([]scored, len(models))
	for i, m := range models {
		score := 0
		desc := strings.ToLower(m.Description + m.Name)
		if strings.Contains(desc, "code") {
			score += 100
		}
		if strings.Contains(desc, "instruct") {
			score += 50
		}
		if m.ContextLength >= 128000 {
			score += 50
		}
		list[i] = scored{m, score}
	}
	for i := 0; i < len(list); i++ {
		for j := i + 1; j < len(list); j++ {
			if list[j].score > list[i].score {
				list[i], list[j] = list[j], list[i]
			}
		}
	}
	result := make([]llm.OpenRouterModel, len(list))
	for i, sc := range list {
		result[i] = sc.m
	}
	return result
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	batches, _ := s.listBatches()
	tmpl := template.Must(template.New("index").Parse(indexHTML))
	tmpl.Execute(w, batches)
}

func (s *Server) handleJobState(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	state := s.activeJob
	s.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(state)
}

// handleBatchesUnified returns a unified view of all batches, queued jobs, and active jobs
func (s *Server) handleBatchesUnified(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	
	// Get completed batches
	var batches []models.BatchRequest
	batchDirs, _ := os.ReadDir(s.dataDir)
	for _, d := range batchDirs {
		if d.IsDir() {
			if batch, err := s.loadBatch(d.Name()); err == nil {
				batches = append(batches, *batch)
			}
		}
	}
	
	// Get queued jobs
	var queued []models.QueuedJob
	for _, job := range s.queue {
		queued = append(queued, job)
	}
	
	// Get active job state
	activeState := s.activeJob
	s.mu.Unlock()
	
	data := struct {
		Active   interface{}            `json:"active"`
		Queued   []models.QueuedJob     `json:"queued"`
		Finished []models.BatchRequest  `json:"finished"`
	}{}
	
	if activeState.Active {
		data.Active = map[string]interface{}{
			"id":           activeState.BatchID,
			"prompt":       activeState.Prompt,
			"target_count": activeState.TargetCount,
			"approved":     activeState.Approved,
			"started_at":   activeState.StartedAt,
		}
	} else {
		data.Active = nil
	}
	
	data.Queued = queued
	data.Finished = batches
	
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(data)
}

func (s *Server) handleBatchControls(w http.ResponseWriter, r *http.Request) {
	batchID := strings.TrimPrefix(r.URL.Path, "/batch/controls/")
	batch, err := s.loadBatch(batchID)
	if err != nil {
		fmt.Fprintf(w, "<div style='padding: 20px; color: #f07178;'>Error: Batch not found</div>")
		return
	}
	tmpl := template.Must(template.New("controls").Parse(batchControlsHTML))
	tmpl.Execute(w, batch)
}

func (s *Server) handleBatchDetails(w http.ResponseWriter, r *http.Request) {
	batchID := strings.TrimPrefix(r.URL.Path, "/batch/details/")
	batch, err := s.loadBatch(batchID)
	if err != nil {
		fmt.Fprintf(w, "<div style='color: #f07178; padding: 2rem; text-align: center;'>Error loading batch details.</div>")
		return
	}
	tmpl := template.Must(template.New("details").Parse(focusedBatchHTML))
	tmpl.Execute(w, batch)
}

func (s *Server) listBatches() ([]models.BatchRequest, error) {
	files, err := os.ReadDir(s.dataDir)
	if err != nil {
		return nil, err
	}
	var batches []models.BatchRequest
	for _, f := range files {
		if f.IsDir() {
			batch, err := s.loadBatch(f.Name())
			if err == nil {
				batches = append(batches, *batch)
			}
		}
	}
	return batches, nil
}

func (s *Server) loadBatch(id string) (*models.BatchRequest, error) {
	path := filepath.Join(s.dataDir, id, "batch.json")
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var batch models.BatchRequest
	if err := json.Unmarshal(data, &batch); err != nil {
		return nil, err
	}
	return &batch, nil
}

func (s *Server) loadSettings() models.Settings {
	path := filepath.Join(s.dataDir, "../settings.json")
	data, err := os.ReadFile(path)
	if err != nil {
		return models.Settings{}
	}
	var settings models.Settings
	json.Unmarshal(data, &settings)
	return settings
}

const indexHTML = `
<!DOCTYPE html>
<html>
<head>
    <title>GISHAR Design Factory</title>
    <script src="https://unpkg.com/htmx.org@1.9.10"></script>
    <style>
        @font-face { font-family: 'Cascadia Code NF'; src: local('Cascadia Code NF'); }
        body { font-family: 'Cascadia Code NF', monospace; background: #1e2030; color: #c0caf5; margin: 0; display: flex; height: 100vh; overflow: hidden; }
        .main-content { flex: 1; display: flex; flex-direction: column; overflow-y: auto; padding: 2rem; }
        .factory-panel { background: #24283b; padding: 2rem; border-radius: 8px; border: 1px solid #3b4261; margin-bottom: 2rem; }
        h1 { color: #89ddff; margin-top: 0; font-size: 2.5rem; display: flex; justify-content: space-between; align-items: center; }
        .btn { background: #769ff0; color: #1e2030; border: none; padding: 10px 20px; border-radius: 4px; cursor: pointer; font-weight: bold; font-family: inherit; }
        .btn:hover { background: #89ddff; }
        .form-group { margin-bottom: 1.5rem; }
        label { display: block; margin-bottom: 0.5rem; color: #769ff0; }
        input, textarea, select { width: 100%; background: #1a1b26; border: 1px solid #3b4261; color: #c0caf5; padding: 10px; border-radius: 4px; font-family: inherit; box-sizing: border-box; }
        .live-feed { width: 450px; background: #1a1b26; border-left: 1px solid #3b4261; display: flex; flex-direction: column; }
        .feed-header { background: #3b4261; padding: 10px 20px; color: #89ddff; font-weight: bold; }
        #feed-content { flex: 1; overflow-y: auto; padding: 1rem; font-size: 0.85rem; line-height: 1.4; }
        .evt { margin-bottom: 0.5rem; }
        .evt-SYSTEM { color: #bb9af7; }
        .evt-GENERATION { color: #769ff0; }
        .evt-VALIDATION { color: #9ece6a; }
        .evt-ERROR { color: #f07178; }
        
        #active-job-panel { background: #1a1b26; padding: 1.5rem; border-radius: 8px; border: 1px solid #769ff0; margin-bottom: 2rem; display: none; }
        .progress-grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(60px, 1fr)); gap: 10px; margin-top: 1rem; }
        .progress-box { height: 35px; background: #1a1b26; border: 1px solid #3b4261; border-radius: 4px; position: relative; overflow: hidden; }
        .progress-fill { position: absolute; top: 0; left: 0; height: 100%; width: 0%; background: #769ff0; transition: width 0.3s ease, background 0.3s ease; }
        .progress-box.complete .progress-fill { background: #9ece6a; }
        .progress-box.error .progress-fill { background: #f07178; }
        .progress-label { position: absolute; width: 100%; text-align: center; font-size: 0.75rem; line-height: 35px; color: #c0caf5; font-weight: bold; z-index: 10; }

        #batch-management-panel { background: #1a1b26; border: 2px solid #3b4261; border-radius: 8px; padding: 1.5rem; margin-bottom: 3rem; }
        
        .batch-grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(280px, 1fr)); gap: 1.5rem; }
        .batch-card { background: #212736; padding: 1.2rem; border-radius: 8px; border: 1px solid #394260; cursor: pointer; position: relative; transition: 0.2s; }
        .batch-card:hover { border-color: #769ff0; background: #242b3d; }
        .select-btn { position: absolute; top: 10px; right: 10px; background: #414868; color: #89ddff; border: none; padding: 6px 12px; border-radius: 4px; font-size: 0.75rem; font-weight: bold; cursor: pointer; z-index: 50; }
        .select-btn:hover { background: #89ddff; color: #1e2030; }
        .batch-stats { display: flex; gap: 8px; margin-top: 8px; }
        .stat-badge { background: #1a1b26; padding: 2px 8px; border-radius: 3px; font-size: 0.7rem; }
        .stat-approved { color: #9ece6a; }
        .stat-failed { color: #f07178; }
        
        #queue-panel { background: #1a1b26; padding: 1.5rem; border-radius: 8px; border: 1px solid #3b4261; margin-bottom: 3rem; }
        .queue-item { display: flex; justify-content: space-between; align-items: center; padding: 12px; background: #24283b; margin-bottom: 5px; border-radius: 4px; border: 1px solid #3b4261; }
        .queue-btn { background: #414868; color: #c0caf5; border: none; padding: 6px 12px; border-radius: 3px; cursor: pointer; font-size: 0.8rem; font-weight: bold; }
        .queue-btn:hover { background: #769ff0; color: #1e2030; }

        /* Viewer/Zoom Modals */
        #batch-modal, #image-zoom-modal { display: none; position: fixed; top: 0; left: 0; width: 100%; height: 100%; background: rgba(15,17,26,0.9); z-index: 3000; justify-content: center; align-items: center; backdrop-filter: blur(8px); }
        .modal-content { background: #1a1b26; padding: 2rem; border-radius: 12px; border: 2px solid #3b4261; max-width: 95%; max-height: 90vh; overflow-y: auto; position: relative; }
        .close-btn { position: fixed; top: 20px; right: 40px; color: #f07178; font-size: 3rem; cursor: pointer; font-weight: bold; z-index: 3100; }
        
        #image-zoom-modal { z-index: 4000; }
        #image-zoom-modal img { max-width: 90%; max-height: 80vh; border: 2px solid #89ddff; border-radius: 8px; }
        .zoom-nav { display: flex; gap: 20px; margin-top: 20px; }

        .details-grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(350px, 1fr)); gap: 2rem; margin-top: 1.5rem; }
        .card { background: #212736; border: 1px solid #394260; border-radius: 8px; padding: 15px; cursor: pointer; transition: 0.2s; }
        .card:hover { border-color: #89ddff; transform: scale(1.02); }
        .img-container { width: 100%; aspect-ratio: 16/9; background: #11121d; border-radius: 4px; overflow: hidden; }
        .img-container img { width: 100%; height: 100%; object-fit: contain; }
    </style>
</head>
<body hx-on:queueUpdated="htmx.trigger('#queue-list', 'load')" hx-on:archiveUpdated="htmx.trigger('.batch-grid', 'load')">
    <div class="main-content">
        <h1>GISHAR Design Factory</h1>

        <!-- 1. ACTIVE JOB PANEL -->
        <div id="active-job-panel">
            <div style="margin-bottom: 15px;">
                <div style="display: flex; justify-content: space-between; align-items: center; margin-bottom: 10px;">
                    <h3 id="job-title" style="margin: 0; color: #89ddff;">Batch: <span id="job-prompt"></span></h3>
                    <button class="btn" style="background: #f07178; padding: 5px 15px;" hx-post="/cancel" hx-swap="none">CANCEL</button>
                </div>
                <div id="job-status" style="font-size: 0.85rem; color: #a9b1d6; margin-bottom: 5px;">
                    Status: <span id="job-mode">Loading...</span>
                </div>
                <div id="job-stats" style="font-size: 0.85rem; color: #7aa2f7;">
                    Attempts: <span id="job-attempts">0</span> | 
                    Pass: <span id="job-pass">0</span> | 
                    Fail: <span id="job-fail">0</span> | 
                    Elapsed: <span id="job-elapsed">0:00</span> | 
                    Current: <span id="job-current-model">-</span>
                </div>
            </div>
            <div id="progress-boxes" class="progress-grid"></div>
        </div>

        <!-- 2. GENERATION FORM -->
        <div class="factory-panel">
            <form hx-post="/generate" hx-swap="none" onsubmit="setTimeout(clearPrompt, 100)">
                <div class="form-group">
                    <label>Design Prompt</label>
                    <input type="text" name="prompt" id="prompt-input" placeholder="Describe the TUI layout..." required>
                </div>
                <div style="display: grid; grid-template-columns: repeat(3, 1fr); gap: 1.5rem; margin-bottom: 1.5rem; background: #1a1b26; padding: 1.5rem; border-radius: 6px;">
                    <div>
                        <div class="form-group"><label>Count</label><input type="number" name="count" value="5" min="1" max="20"></div>
                        <label style="display: flex; align-items: center; gap: 10px; cursor: pointer;"><input type="checkbox" name="local_only" style="width: auto;"> LOCAL ONLY</label>
                    </div>
                    <div>
                        <label style="display: flex; align-items: center; gap: 10px; cursor: pointer; margin-bottom: 10px;"><input type="checkbox" name="enable_paid" style="width: auto;"> ENABLE PAID</label>
                        <label style="display: flex; align-items: center; gap: 10px; cursor: pointer;"><input type="checkbox" name="serial" style="width: auto;"> SEQUENTIAL</label>
                    </div>
                    <div>
                        <div class="form-group"><label>Benchmark Mode</label>
                        <select name="benchmark">
                            <option value="none">Standard Pool</option>
                            <option value="kratos">Kratos (GPU)</option>
                            <option value="ergaster">Ergaster (CPU)</option>
                            <option value="openrouter_random">OR (Random)</option>
                        </select></div>
                    </div>
                </div>
                <div class="form-group"><label>Validation Criteria</label><textarea name="criteria" rows="2">Must use Tokyo Night colors, must have a top menu bar, 16:9 ratio</textarea></div>
                <button type="submit" class="btn" style="width: 100%; font-size: 1.2rem; padding: 15px;">ADD TO QUEUE</button>
            </form>
        </div>

        <!-- 3. JOB QUEUE PANEL -->
        <div id="queue-panel">
            <h2 style="margin: 0 0 1rem 0; color: #bb9af7;">Job Queue</h2>
            <div id="queue-list" hx-get="/queue/list" hx-trigger="load, queueUpdated from:body, every 3s">
                Loading queue...
            </div>
        </div>

        <!-- 4. PERSISTENT BATCH CONTROLS -->
        <div id="batch-management-panel">
            <h2 style="margin: 0 0 1rem 0; color: #89ddff; font-size: 1.5rem;">Batch Management Controls</h2>
            <div id="selected-batch-actions">
                <p style="color: #565f89; text-align: center; margin: 2rem 0;">Click SELECT on a batch card below to manage results.</p>
            </div>
        </div>

        <!-- 5. BATCH ARCHIVE -->
        <h2 style="color: #769ff0; margin-top: 1rem;">Batch Archive</h2>
        <div class="batch-grid" hx-get="/" hx-select=".batch-grid > *" hx-trigger="load, every 10s, archiveUpdated from:body">
            {{range .}}
            <div class="batch-card" onclick="openBatchModal('{{.ID}}')">
                <button class="select-btn" 
                        onclick="selectBatch('{{.ID}}', event)">SELECT</button>
                <h3 style="margin-top: 0; color: #89ddff; padding-right: 80px;">{{.Prompt}}</h3>
                <p style="font-size: 0.8rem; color: #565f89;">{{.CreatedAt.Format "Jan 02, 15:04"}} | {{.Count}} variants</p>
                <div class="batch-stats">
                    <span class="stat-badge stat-approved">✓ {{.ApprovedCount}} approved</span>
                    <span class="stat-badge stat-failed">✗ {{.Count}} total</span>
                </div>
            </div>
            {{end}}
        </div>
    </div>

    <div class="live-feed">
        <div class="feed-header">LIVE ORCHESTRATOR FEED</div>
        <div id="feed-content"><div class="evt-SYSTEM">Waiting for trigger...</div></div>
    </div>

    <!-- BATCH VIEWER MODAL -->
    <div id="batch-modal">
        <div class="close-btn" onclick="closeModals()">&times;</div>
        <div class="modal-content" id="batch-modal-content"></div>
    </div>

    <!-- IMAGE ZOOM MODAL -->
    <div id="image-zoom-modal">
        <div class="close-btn" onclick="closeZoom()">&times;</div>
        <img id="zoom-img" src="">
        <div class="zoom-nav">
            <button class="btn" onclick="navZoom(-1)">PREVIOUS</button>
            <button class="btn" style="background: #9ece6a; color: #1e2030;" onclick="exportCurrent()">EXPORT DESIGN BASIS</button>
            <button class="btn" onclick="navZoom(1)">NEXT</button>
        </div>
    </div>

    <script>
        let isJobActive = false;
        let zoomIndex = 0;
        let currentBatchID = "";

        window.onbeforeunload = function() { if (isJobActive) return "A job is active."; };

        function selectBatch(id, event) {
            event.stopPropagation();
            htmx.ajax('GET', '/batch/controls/' + id, {target: '#selected-batch-actions', swap: 'innerHTML'});
        }

        function openBatchModal(id) {
            currentBatchID = id;
            htmx.ajax('GET', '/batch/details/' + id, {target: '#batch-modal-content', swap: 'innerHTML'});
            document.getElementById('batch-modal').style.display = 'flex';
        }

        function zoomMockup(src, idx, event) {
            if (event) event.stopPropagation();
            zoomIndex = idx;
            document.getElementById('zoom-img').src = src;
            document.getElementById('image-zoom-modal').style.display = 'flex';
        }

        function navZoom(dir) {
            const cards = document.querySelectorAll('#batch-modal-content .card img');
            if (cards.length === 0) return;
            zoomIndex = (zoomIndex + dir + cards.length) % cards.length;
            document.getElementById('zoom-img').src = cards[zoomIndex].src;
        }

        function exportCurrent() {
            if (!currentBatchID) return;
            window.location.href = '/batch/export/' + currentBatchID;
        }

        function closeZoom() { document.getElementById('image-zoom-modal').style.display = 'none'; }
        function closeModals() { document.getElementById('batch-modal').style.display = 'none'; }
        function clearPrompt() { document.getElementById('prompt-input').value = ''; }
        
        document.addEventListener('keydown', (e) => {
            if (document.getElementById('image-zoom-modal').style.display === 'flex') {
                if (e.key === 'ArrowLeft') navZoom(-1);
                if (e.key === 'ArrowRight') navZoom(1);
                if (e.key === 'Escape') closeZoom();
            } else if (document.getElementById('batch-modal').style.display === 'flex') {
                if (e.key === 'Escape') closeModals();
            }
        });

        const ws = new WebSocket((window.location.protocol === 'https:' ? 'wss:' : 'ws:') + '//' + window.location.host + '/ws');
        
        // Restore job state on page load
        let startTime = null;
        fetch('/job/state')
            .then(r => r.json())
            .then(state => {
                if (state.active) {
                    isJobActive = true;
                    document.getElementById('active-job-panel').style.display = 'block';
                    restoreJobPanel(state);
                }
            })
            .catch(() => {});

        function restoreJobPanel(state) {
            const grid = document.getElementById('progress-boxes');
            grid.innerHTML = '';
            
            // Update job info
            document.getElementById('job-prompt').textContent = state.prompt || '';
            document.getElementById('job-mode').textContent = state.serial ? 'Sequential' : 'Parallel';
            document.getElementById('job-current-model').textContent = state.current_model || '-';
            
            // Create boxes for all expected candidates
            for (let i = 0; i < state.target_count; i++) {
                const box = document.createElement('div');
                box.id = 'pbox-' + i;
                box.className = 'progress-box';
                box.innerHTML = '<div class="progress-label">#' + (i+1) + '</div><div class="progress-fill"></div>';
                grid.appendChild(box);
            }
        }
        
        ws.onmessage = function(event) {
            const data = JSON.parse(event.data);
            if (data.type === 'PROGRESS') {
                if (data.message === 'BATCH_INIT') {
                    isJobActive = true;
                    document.getElementById('active-job-panel').style.display = 'block';
                    startTime = new Date();
                    const grid = document.getElementById('progress-boxes');
                    grid.innerHTML = '';
                    for (let i = 0; i < data.candidate_idx; i++) {
                        const box = document.createElement('div');
                        box.id = 'pbox-' + i;
                        box.className = 'progress-box';
                        box.innerHTML = '<div class="progress-label">#' + (i+1) + '</div><div class="progress-fill"></div>';
                        grid.appendChild(box);
                    }
                } else if (data.message === 'NEW_CANDIDATE') {
                    // Dynamic grid expansion for serial mode
                    const grid = document.getElementById('progress-boxes');
                    const idx = data.candidate_idx;
                    const box = document.createElement('div');
                    box.id = 'pbox-' + idx;
                    box.className = 'progress-box';
                    box.innerHTML = '<div class="progress-label">#' + (idx+1) + '</div><div class="progress-fill"></div>';
                    grid.appendChild(box);
                } else if (data.message === 'QUEUE_UPDATE') {
                    document.body.dispatchEvent(new Event('queueUpdated'));
                } else {
                    const box = document.getElementById('pbox-' + data.candidate_idx);
                    if (box) {
                        const fill = box.querySelector('.progress-fill');
                        fill.style.width = (data.progress * 100) + '%';
                        if (data.progress >= 1.0) box.classList.add('complete');
                    }
                }
            }
            if (data.type === 'SYSTEM' && data.message.includes("complete")) {
                isJobActive = false;
                setTimeout(() => { document.getElementById('active-job-panel').style.display = 'none'; }, 5000);
            }
            if (data.type === 'GENERATION' || data.type === 'VALIDATION') {
                const box = document.getElementById('pbox-' + data.candidate_idx);
                if (box) {
                    const fill = box.querySelector('.progress-fill');
                    fill.style.width = (data.progress * 100) + '%';
                    if (data.status === 'ERROR' && data.type === 'GENERATION') box.classList.add('error');
                }
            }
            const feed = document.getElementById('feed-content');
            const div = document.createElement('div');
            div.className = 'evt evt-' + data.type;
            const time = new Date(data.time).toLocaleTimeString([], {hour: '2-digit', minute:'2-digit', second:'2-digit'});
            div.innerText = '[' + time + '] ' + data.message;
            feed.appendChild(div);
            feed.scrollTop = feed.scrollHeight;
            if (data.message.includes("complete")) htmx.trigger('.batch-grid', 'load');
        };
    </script>
</body>
</html>
`

const queueHTML = `
<div style="margin-bottom: 15px; display: flex; justify-content: flex-end;">
    <button class="btn" style="background: {{if .Paused}}#9ece6a{{else}}#f07178{{end}}; color: #1e2030;" hx-post="/queue/toggle" hx-swap="outerHTML">
        {{if .Paused}}START QUEUE PROCESSING{{else}}PAUSE QUEUE{{end}}
    </button>
</div>
{{if .Jobs}}
    {{range .Jobs}}
    <div class="queue-item">
        <div style="flex: 1;">
            <strong style="color: #769ff0;">{{.Prompt}}</strong>
            <p style="font-size: 0.8rem; color: #565f89; margin: 4px 0 0 0;">Pending | {{.Count}} variants | {{if .Serial}}SERIAL{{else}}PARALLEL{{end}}</p>
        </div>
        <div style="display: flex; gap: 8px;">
            <button class="queue-btn" hx-post="/queue/move?id={{.ID}}&dir=top" hx-swap="none">MOVE TO TOP</button>
            <button class="queue-btn" hx-post="/queue/move?id={{.ID}}&dir=down" hx-swap="none">DEFER</button>
            <button class="queue-btn" style="background: #f07178; color: #1e2030;" hx-post="/queue/delete?id={{.ID}}" hx-swap="none">DELETE</button>
        </div>
    </div>
    {{end}}
{{else}}
    <p style="color: #565f89; text-align: center; padding: 10px;">Pending queue is empty.</p>
{{end}}
`

const batchControlsHTML = `
<div style="display: flex; justify-content: space-between; align-items: center; background: #24283b; padding: 20px; border-radius: 8px; border: 1px solid #769ff0; animation: fadeIn 0.3s;">
    <div style="flex: 1;">
        <span style="color: #565f89; font-size: 0.8rem; text-transform: uppercase; font-weight: bold; letter-spacing: 0.05em;">Managing Batch:</span>
        <h3 style="margin: 8px 0 0 0; color: #89ddff; font-size: 1.4rem;">{{.Prompt}}</h3>
    </div>
    <div style="display: flex; gap: 12px;">
        <button class="btn" style="background: #9ece6a; color: #1e2030;" hx-post="/requeue?id={{.ID}}" hx-swap="outerHTML">REQUEUE (CLONE)</button>
        <button class="btn" style="background: #bb9af7; color: #1e2030;" hx-post="/queue/move?id={{.ID}}&dir=top" hx-swap="outerHTML">FORCE START</button>
        <button class="btn" style="background: #f07178; color: #1e2030;" hx-post="/batch/delete?id={{.ID}}" hx-confirm="Are you sure?" hx-swap="outerHTML">DELETE ARCHIVE</button>

        <button class="btn" style="background: #414868;" onclick="openBatchModal('{{.ID}}')">RE-OPEN VIEW</button>
    </div>
</div>
<style>
@keyframes fadeIn { from { opacity: 0; transform: translateY(10px); } to { opacity: 1; transform: translateY(0); } }
</style>
`

const focusedBatchHTML = `
<div style="padding: 1rem;">
    <h2 style="color: #89ddff; margin-bottom: 2rem; border-bottom: 2px solid #3b4261; padding-bottom: 1rem;">Batch Results: {{.Prompt}}</h2>
    <div class="details-grid">
        {{range $i, $res := .Results}}
        <div class="card" onclick="zoomMockup('/output/{{$.ID}}/mockup_{{$i}}.svg', {{$i}}, event)">
            <div class="img-container"><img src="/output/{{$.ID}}/mockup_{{$i}}.svg"></div>
            <div style="margin-top: 15px; border-top: 1px solid #3b4261; padding-top: 10px;">
                <div style="display: flex; justify-content: space-between; align-items: center; margin-bottom: 10px;">
                    <span style="font-size: 0.85rem; font-weight: bold; color: {{if eq .ValidationStatus "Approved"}}#9ece6a{{else}}#f07178{{end}};">{{.ValidationStatus}}</span>
                    <span style="font-size: 0.75rem; color: #565f89;">{{.GeneratorModel}}</span>
                </div>
                <div style="background: #1a1b26; padding: 8px; border-radius: 4px; font-size: 0.75rem; color: #a9b1d6; max-height: 80px; overflow-y: auto;">
                    <strong>Validator Feedback:</strong><br>
                    {{.JustificationAnalysis}}
                </div>
            </div>
        </div>
        {{end}}
    </div>
</div>
`
