package server

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/sashabaranov/go-openai"
	"google.golang.org/genai"

	"github.com/stinkyfingers/chadedwardsapi/auth"
	"github.com/stinkyfingers/chadedwardsapi/email"
	"github.com/stinkyfingers/chadedwardsapi/photo"
	"github.com/stinkyfingers/chadedwardsapi/request"
	"github.com/stinkyfingers/chadedwardsapi/sms"
	"github.com/stinkyfingers/chadedwardsapi/storage"
)

type Server struct {
	Storage storage.Storage
	SMS     sms.SMS
}

type Suggestion struct {
	Message string `json:"message"`
	Song    string `json:"song"`
	Artist  string `json:"artist"`
}

type Permission map[string]time.Time // ip:time

var (
	timeout = time.Minute * 10
)

func NewServer(profile string) (*Server, error) {
	storage, err := storage.NewS3(profile)
	if err != nil {
		return nil, err
	}

	return &Server{
		Storage: storage,
		SMS:     sms.NewNexmo(),
	}, nil
}

// NewMux returns the router
func NewMux(s *Server) (http.Handler, error) {
	gcp := &auth.GCP{}
	mux := http.NewServeMux()
	mux.Handle("/requests", cors(s.HandleListRequests))
	mux.Handle("/request", cors(s.HandlePostRequest))
	mux.Handle("/auth", cors(gcp.Middleware(status)))            // route to test auth
	mux.Handle("/test", cors(gcp.Middleware(s.HandleProtected))) // route to test auth
	mux.Handle("/photos/public/list", cors(s.HandleListPublicPhotos))
	mux.Handle("/photos/list", cors(s.HandleListPhotos))
	mux.Handle("/photos/update", cors(gcp.Middleware(s.HandleUpdatePhotos)))
	mux.Handle("/photos/upload", cors(gcp.Middleware(s.HandleUploadPhotos)))
	mux.Handle("/photos/delete", cors(gcp.Middleware(s.HandleDeletePhoto)))
	mux.Handle("/chatgpt", cors(s.HandleChatGPT))
	mux.Handle("/gemini", cors(s.HandleGemini))
	mux.Handle("/health", cors(status))
	return mux, nil
}

func isPermittedOrigin(origin string) string {
	var permittedOrigins = []string{
		"http://localhost:3000",
		"https://chadedwardsband.com",
		"https://www.chadedwardsband.com",
		"http://localhost:3001",
		"http://localhost:4000",
	}
	for _, permittedOrigin := range permittedOrigins {
		if permittedOrigin == origin {
			return origin
		}
	}
	return ""
}

func cors(handler http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		permittedOrigin := isPermittedOrigin(r.Header.Get("Origin"))
		w.Header().Set("Access-Control-Allow-Origin", permittedOrigin)
		w.Header().Set("Access-Control-Allow-Methods", "POST, GET, OPTIONS, PUT, DELETE")
		w.Header().Set("Access-Control-Allow-Headers", "Accept, Content-Type, Content-Length, Accept-Encoding, X-CSRF-Token, Authorization")
		if r.Method == "OPTIONS" {
			return
		}
		next := http.HandlerFunc(handler)
		next.ServeHTTP(w, r)
	})
}

func status(w http.ResponseWriter, r *http.Request) {
	status := struct {
		Health string `json:"health"`
	}{
		"healthy",
	}
	j, err := json.Marshal(status)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Write(j)
}

func (s *Server) HandleListRequests(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" {
		httpError(w, "invalid method", http.StatusBadRequest)
		return
	}
	requests, err := s.Storage.Read(storage.BUCKET_API, storage.KEY_REQUESTS)
	if err != nil {
		log.Print("error reading requests: ", err)
		httpError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Add("Content-Type", "application/json")
	err = json.NewEncoder(w).Encode(requests)
	if err != nil {
		log.Print("error encoding response: ", err)
		httpError(w, err.Error(), http.StatusInternalServerError)
		return
	}
}

func (s *Server) HandlePostRequest(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		httpError(w, "invalid method", http.StatusBadRequest)
		return
	}

	var req request.Request
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httpError(w, err.Error(), http.StatusBadRequest)
		return
	}
	if req.Song == "" || req.Artist == "" {
		httpError(w, "song and artist required", http.StatusBadRequest)
		return
	}
	req.Time = time.Now()
	if err := s.Storage.CheckPermission(req.Session); err != nil {
		log.Print("error checking permission: ", err)
		httpError(w, err.Error(), http.StatusForbidden)
		return
	}

	requests, err := s.Storage.Read(storage.BUCKET_API, storage.KEY_REQUESTS)
	if err != nil {
		httpError(w, err.Error(), http.StatusForbidden)
		return
	}
	requests = append(requests, req)

	if err := s.Storage.Write(storage.BUCKET_API, storage.KEY_REQUESTS, requests); err != nil {
		log.Print("error writing request: ", err)
		httpError(w, err.Error(), http.StatusInternalServerError)
		return
	}

	if err := email.SendEmail(req); err != nil {
		log.Print("error sending email: ", err)
		httpError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Add("Content-Type", "application/json")
	err = json.NewEncoder(w).Encode(req)
	if err != nil {
		log.Print("error encoding response: ", err)
		httpError(w, err.Error(), http.StatusInternalServerError)
		return
	}
}

func (s *Server) HandleRequest(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		httpError(w, "invalid method", http.StatusBadRequest)
		return
	}

	var req request.Request
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httpError(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := s.Storage.CheckPermission(req.Session); err != nil {
		log.Print("error checking permission: ", err)
		httpError(w, err.Error(), http.StatusForbidden)
		return
	}
	if err := s.SMS.Send(req); err != nil {
		log.Print("error sending sms: ", err)
		httpError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	log.Println("request received: ", req)
	w.Header().Add("Content-Type", "application/json")
	err := json.NewEncoder(w).Encode(req)
	if err != nil {
		log.Print("error encoding response: ", err)
		httpError(w, err.Error(), http.StatusInternalServerError)
		return
	}
}

func (s *Server) HandleListPublicPhotos(w http.ResponseWriter, r *http.Request) {
	urls, err := s.Storage.List(storage.PUBLIC_IMAGE_BUCKET)
	if err != nil {
		httpError(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.Header().Add("Content-Type", "application/json")
	err = json.NewEncoder(w).Encode(urls)
	if err != nil {
		log.Print("error encoding response: ", err)
		httpError(w, err.Error(), http.StatusInternalServerError)
		return
	}
}

func (s *Server) HandleListPhotos(w http.ResponseWriter, r *http.Request) {
	reader, err := s.Storage.Get(storage.BUCKET_API, storage.KEY_PHOTOS)
	if err != nil {
		httpError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	var metadata map[string]photo.Metadata
	if err = json.NewDecoder(reader).Decode(&metadata); err != nil {
		httpError(w, err.Error(), http.StatusInternalServerError)
		return
	}

	type PhotoDatum struct {
		Thumbnail string `json:"thumbnail"`
		Image     string `json:"image"`
		photo.Metadata
	}
	var photodata []PhotoDatum
	for _, data := range metadata {
		photodata = append(photodata, PhotoDatum{
			Thumbnail: fmt.Sprintf("https://%s.s3.amazonaws.com/%s", storage.BUCKET_THUMBNAILS, data.Filename),
			Image:     fmt.Sprintf("https://%s.s3.amazonaws.com/%s", storage.BUCKET_IMAGES, data.Filename),
			Metadata:  data,
		})
	}

	w.Header().Add("Content-Type", "application/json")
	err = json.NewEncoder(w).Encode(photodata)
	if err != nil {
		log.Print("error encoding response: ", err)
		httpError(w, err.Error(), http.StatusInternalServerError)
		return
	}
}

func (s *Server) HandleUpdatePhotos(w http.ResponseWriter, r *http.Request) {
	var photoMetadata map[string]photo.Metadata
	err := json.NewDecoder(r.Body).Decode(&photoMetadata)
	if err != nil {
		httpError(w, err.Error(), http.StatusBadRequest)
		return
	}
	reader, err := s.Storage.Get(storage.BUCKET_API, storage.KEY_PHOTOS)
	if err != nil {
		httpError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	var metadata map[string]photo.Metadata
	err = json.NewDecoder(reader).Decode(&metadata)
	if err != nil {
		httpError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	for k, v := range photoMetadata {
		metadata[k] = v
	}
	if err = s.Storage.Write(storage.BUCKET_API, storage.KEY_PHOTOS, metadata); err != nil {
		httpError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Add("Content-Type", "application/json")
	err = json.NewEncoder(w).Encode(photoMetadata)
	if err != nil {
		log.Print("error encoding response: ", err)
		httpError(w, err.Error(), http.StatusInternalServerError)
		return
	}
}

func (s *Server) HandleUploadPhotos(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		httpError(w, "invalid method", http.StatusBadRequest)
		return
	}

	var photoRequests []photo.GooglePhotoRequest
	err := json.NewDecoder(r.Body).Decode(&photoRequests)
	if err != nil {
		httpError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	metadataMap := make(map[string]photo.Metadata)
	revertFunc := func() { // func to un-write these images & thumbnails
		for _, photoRequest := range photoRequests {
			s.Storage.Delete(storage.BUCKET_IMAGES, photoRequest.ID)
			s.Storage.Delete(storage.BUCKET_THUMBNAILS, photoRequest.ID)
		}
	}
	for _, photoRequest := range photoRequests {
		if photoRequest.ID == "" {
			revertFunc()
			httpError(w, "no photo filename provided", http.StatusInternalServerError)
			return
		}
		file, err := photo.GetGooglePhoto(photoRequest)
		if err != nil {
			revertFunc()
			httpError(w, err.Error(), http.StatusInternalServerError)
			return
		}
		defer os.Remove(file.Name())
		if photoRequest.MimeType != "image/jpeg" {
			revertFunc()
			httpError(w, "invalid mime type", http.StatusBadRequest)
			return
		}
		// TODO enable png if/when we get converter below working
		if !strings.HasSuffix(strings.ToLower(photoRequest.Filename), ".jpg") && !strings.HasSuffix(strings.ToLower(photoRequest.Filename), ".jpeg") {
			revertFunc()
			httpError(w, "invalid file extension", http.StatusBadRequest)
			return
		}

		if strings.HasSuffix(strings.ToLower(photoRequest.Filename), ".png") {
			err = photo.PngToJpg(file.Name(), file) // TODO not working
			if err != nil {
				revertFunc()
				httpError(w, err.Error(), http.StatusInternalServerError)
				return
			}
		}
		// thumbnail
		thumbnail, err := photo.CreateThumbnail(file.Name())
		if err != nil {
			log.Println("error creating thumbnail: ", err)
		}
		defer os.Remove(thumbnail)
		if err = s.Storage.Upload(storage.BUCKET_THUMBNAILS, photoRequest.ID, thumbnail); err != nil {
			revertFunc()
			httpError(w, err.Error(), http.StatusInternalServerError)
			return
		}

		if err = s.Storage.Upload(storage.BUCKET_IMAGES, photoRequest.ID, file.Name()); err != nil {
			revertFunc()
			httpError(w, err.Error(), http.StatusInternalServerError)
			return
		}
		photoRequest.Metadata.Filename = photoRequest.ID
		metadataMap[photoRequest.ID] = photoRequest.Metadata
	}
	// update custom metadata
	res, err := s.Storage.Get(storage.BUCKET_API, storage.KEY_PHOTOS)
	if err != nil {
		revertFunc()
		httpError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	var metadata map[string]photo.Metadata
	err = json.NewDecoder(res).Decode(&metadata)
	if err != nil {
		revertFunc()
		httpError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	photo.UpdateMetadata(metadataMap, metadata)
	if err = s.Storage.Write(storage.BUCKET_API, storage.KEY_PHOTOS, metadata); err != nil {
		revertFunc()
		httpError(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.Header().Add("Content-Type", "application/json")
	if err = json.NewEncoder(w).Encode(photoRequests); err != nil {
		revertFunc()
		httpError(w, err.Error(), http.StatusInternalServerError)
		return
	}
}

func (s *Server) HandleDeletePhoto(w http.ResponseWriter, r *http.Request) {
	if r.Method != "DELETE" {
		httpError(w, "invalid method", http.StatusBadRequest)
		return
	}

	name := r.URL.Query().Get("name")
	if name == "" {
		httpError(w, "missing name", http.StatusBadRequest)
		return
	}
	if err := s.Storage.Delete(storage.BUCKET_IMAGES, name); err != nil {
		httpError(w, "missing name", http.StatusBadRequest)
		return
	}
	if err := s.Storage.Delete(storage.BUCKET_THUMBNAILS, name); err != nil {
		httpError(w, "missing name", http.StatusBadRequest)
		return
	}
	resp, err := s.Storage.Get(storage.BUCKET_API, storage.KEY_PHOTOS)
	if err != nil {
		httpError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	var metadata map[string]photo.Metadata
	err = json.NewDecoder(resp).Decode(&metadata)
	if err != nil {
		httpError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	delete(metadata, name)
	if err = s.Storage.Write(storage.BUCKET_API, storage.KEY_PHOTOS, metadata); err != nil {
		httpError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	httpSuccess(w)
}

// HandleProtected is a handler to test protected routes.
func (s *Server) HandleProtected(w http.ResponseWriter, r *http.Request) {
	keys, err := s.Storage.List(storage.BUCKET_IMAGES)
	if err != nil {
		httpError(w, err.Error(), http.StatusInternalServerError)
		return
	}

	f, err := s.Storage.Get(storage.BUCKET_IMAGES, keys[0])
	if err != nil {
		httpError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	metadata, err := photo.GetExifData(f)
	if err != nil {
		httpError(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.Header().Add("Content-Type", "application/json")
	err = json.NewEncoder(w).Encode(metadata)
	if err != nil {
		log.Print("error encoding response: ", err)
		httpError(w, err.Error(), http.StatusInternalServerError)
		return
	}
}

type ChatGPTRequest struct {
	Message string `json:"message"`
}

type ChatGPTResponse struct {
	Response string `json:"response"`
}

// HandleChatGPT handles ChatGPT completion requests with country western persona
func (s *Server) HandleChatGPT(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		httpError(w, "invalid method", http.StatusBadRequest)
		return
	}

	var req ChatGPTRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httpError(w, err.Error(), http.StatusBadRequest)
		return
	}

	if req.Message == "" {
		httpError(w, "message is required", http.StatusBadRequest)
		return
	}

	// Get OpenAI API key from environment
	apiKey := os.Getenv("OPENAI_API_KEY")
	if apiKey == "" {
		log.Print("OPENAI_API_KEY not set")
		httpError(w, "OpenAI API key not configured", http.StatusInternalServerError)
		return
	}

	// Create OpenAI client
	client := openai.NewClient(apiKey)

	// Create the system role with country western persona
	systemRole := openai.ChatCompletionMessage{
		Role:    openai.ChatMessageRoleSystem,
		Content: "You are an assistant that speaks like a stereotypical country western musician. Be sure to include some country slang and cliches (such as tailgates, muddy tires, cutoff jeans, camo hats, shitty macrobrewed beer brands, cheating on your wife, etc.) in your response.",
	}

	// Create user message
	userMessage := openai.ChatCompletionMessage{
		Role:    openai.ChatMessageRoleUser,
		Content: req.Message,
	}

	// Make the completion request
	resp, err := client.CreateChatCompletion(
		context.Background(),
		openai.ChatCompletionRequest{
			Model: openai.GPT3Dot5Turbo,
			Messages: []openai.ChatCompletionMessage{
				systemRole,
				userMessage,
			},
		},
	)

	if err != nil {
		log.Printf("ChatCompletion error: %v", err)
		httpError(w, "Failed to get response from ChatGPT", http.StatusInternalServerError)
		return
	}

	if len(resp.Choices) == 0 {
		httpError(w, "No response from ChatGPT", http.StatusInternalServerError)
		return
	}

	response := ChatGPTResponse{
		Response: resp.Choices[0].Message.Content,
	}

	w.Header().Add("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(response); err != nil {
		log.Print("error encoding response: ", err)
		httpError(w, err.Error(), http.StatusInternalServerError)
		return
	}
}

type GeminiRequest struct {
	Message string `json:"message"`
}

type GeminiResponse struct {
	Response string `json:"response"`
}

// HandleGemini handles Gemini completion requests
func (s *Server) HandleGemini(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		httpError(w, "invalid method", http.StatusBadRequest)
		return
	}

	var req GeminiRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httpError(w, err.Error(), http.StatusBadRequest)
		return
	}

	if req.Message == "" {
		httpError(w, "message is required", http.StatusBadRequest)
		return
	}

	apiKey := os.Getenv("GEMINI_API_KEY")
	if apiKey == "" {
		log.Print("GEMINI_API_KEY not set")
		httpError(w, "Gemini API key not configured", http.StatusInternalServerError)
		return
	}

	client, err := genai.NewClient(r.Context(), nil)
	if err != nil {
		httpError(w, "Failed to create Gemini client", http.StatusInternalServerError)
		return
	}

	result, err := client.Models.GenerateContent(
		r.Context(),
		"gemini-2.5-flash",
		genai.Text(req.Message),
		nil,
	)
	if err != nil {
		log.Printf("Gemini API error: %v", err)
		httpError(w, "Failed to get response from Gemini", http.StatusInternalServerError)
		return
	}

	geminiResponse := GeminiResponse{
		Response: result.Text(),
	}

	w.Header().Add("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(geminiResponse); err != nil {
		log.Print("error encoding response: ", err)
		httpError(w, err.Error(), http.StatusInternalServerError)
		return
	}
}

func httpError(w http.ResponseWriter, errStr string, code int) {
	j, err := json.Marshal(map[string]interface{}{
		"error": errStr,
		"code":  code,
	})
	if err != nil {
		http.Error(w, err.Error(), code)
		return
	}
	w.Header().Add("Content-Type", "application/json")
	w.Write(j)
}

func httpSuccess(w http.ResponseWriter) {
	j, err := json.Marshal(map[string]interface{}{
		"success": true,
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Add("Content-Type", "application/json")
	w.Write(j)
}
