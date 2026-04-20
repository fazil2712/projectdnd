package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"time"

	"golang.org/x/oauth2/google"
)

const (
	projectID = "gen-lang-client-0112433354" // Must be the ID (e.g., projectdnd-12345)
	location  = "us-central1"
	modelID   = "veo-3.1-fast-generate-001"
)

// Operation represents the Long-Running Operation returned by Vertex AI
type Operation struct {
	Name     string         `json:"name"`
	Done     bool           `json:"done"`
	Response map[string]any `json:"response,omitempty"`
	Error    map[string]any `json:"error,omitempty"`
}

func main() {
	ctx := context.Background()

	// 1. Get Authentication Token automatically from your environment
	// (Ensure you have run `gcloud auth application-default login` in your terminal)
	tokenSource, err := google.DefaultTokenSource(ctx, "https://www.googleapis.com/auth/cloud-platform")
	if err != nil {
		log.Fatalf("Failed to get token source: %v", err)
	}
	token, err := tokenSource.Token()
	if err != nil {
		log.Fatalf("Failed to get auth token: %v", err)
	}

	// 2. Prepare the Request Body
	payload := map[string]any{
		"instances": []map[string]any{
			{
				"prompt": "A cinematic drone shot flying over a lush, futuristic alien jungle at sunset.",
			},
		},
		"parameters": map[string]any{
			"aspectRatio": "16:9",
		},
	}
	bodyBytes, _ := json.Marshal(payload)

	// 3. Trigger the Video Generation (LRO)
	url := fmt.Sprintf("https://%s-aiplatform.googleapis.com/v1beta1/projects/%s/locations/%s/publishers/google/models/%s:predictLongRunning",
		location, projectID, location, modelID)

	req, _ := http.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Authorization", "Bearer "+token.AccessToken)
	req.Header.Set("Content-Type", "application/json")

	fmt.Println("Sending request to Veo API...")
	client := &http.Client{}
	resp, err := client.Do(req)
	if err != nil {
		log.Fatalf("HTTP request failed: %v", err)
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		log.Fatalf("API Error (%d): %s", resp.StatusCode, string(respBody))
	}

	var operation Operation
	json.Unmarshal(respBody, &operation)
	fmt.Printf("Operation started successfully!\nOperation ID: %s\n\n", operation.Name)

	// 4. Poll the Operation until Done
	// Generative models use a special POST endpoint called 'fetchPredictOperation'
	pollUrl := fmt.Sprintf("https://%s-aiplatform.googleapis.com/v1beta1/projects/%s/locations/%s/publishers/google/models/%s:fetchPredictOperation",
		location, projectID, location, modelID)

	for !operation.Done {
		fmt.Println("Video is still generating... Waiting 30 seconds.")
		time.Sleep(30 * time.Second)

		// The operationName must be sent in the request body
		pollPayload := map[string]string{
			"operationName": operation.Name,
		}
		pollBytes, _ := json.Marshal(pollPayload)

		pollReq, _ := http.NewRequest("POST", pollUrl, bytes.NewBuffer(pollBytes))
		pollReq.Header.Set("Authorization", "Bearer "+token.AccessToken)
		pollReq.Header.Set("Content-Type", "application/json")

		pollResp, err := client.Do(pollReq)
		if err != nil {
			log.Fatalf("Polling network request failed: %v", err)
		}

		pollBody, _ := io.ReadAll(pollResp.Body)
		pollResp.Body.Close()

		if pollResp.StatusCode != http.StatusOK {
			log.Fatalf("Polling returned API Error (%d): %s", pollResp.StatusCode, string(pollBody))
		}

		err = json.Unmarshal(pollBody, &operation)
		if err != nil {
			log.Fatalf("Failed to parse polling response: %v\nRaw response: %s", err, string(pollBody))
		}

		if operation.Error != nil {
			log.Fatalf("Video generation failed: %v", operation.Error)
		}
	}

	// 5. Extract and save the video locally
	fmt.Println("\n=== EXTRACTING VIDEO DATA ===")

	// Recursively search the payload for the giant base64 video string.
	// This safely bypasses any JSON schema naming changes by Google.
	var base64Data string
	var findVideo func(data any)
	findVideo = func(data any) {
		if base64Data != "" {
			return // Stop searching if we already found it
		}
		switch v := data.(type) {
		case string:
			if len(v) > 50000 { // The base64 video will be millions of characters
				base64Data = v
			}
		case map[string]any:
			for _, val := range v {
				findVideo(val)
			}
		case []any:
			for _, val := range v {
				findVideo(val)
			}
		}
	}

	findVideo(operation.Response)

	if base64Data == "" {
		// Save the raw response to a file to NEVER flood your terminal again
		respBytes, _ := json.MarshalIndent(operation.Response, "", "  ")
		os.WriteFile("api_response_debug.json", respBytes, 0644)
		log.Fatalf("Could not find the video string. The raw JSON has been safely saved to 'api_response_debug.json' so you can inspect it without crashing the terminal.")
	}

	fmt.Println("Found video data! Decoding base64 string...")
	videoBytes, err := base64.StdEncoding.DecodeString(base64Data)
	if err != nil {
		log.Fatalf("Failed to decode base64 data: %v", err)
	}

	// Write the binary bytes to an .mp4 file
	filename := "veo_output.mp4"
	err = os.WriteFile(filename, videoBytes, 0644)
	if err != nil {
		log.Fatalf("Failed to save file to disk: %v", err)
	}

	fmt.Printf("Success! Video saved locally as %s\n", filename)
}
