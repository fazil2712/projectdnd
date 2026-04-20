package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
)

// 1. Add GenerationConfig to the request struct
type GeminiImageRequest struct {
	Contents []struct {
		Role  string `json:"role"`
		Parts []struct {
			Text string `json:"text"`
		} `json:"parts"`
	} `json:"contents"`
	GenerationConfig struct {
		ResponseModalities []string `json:"responseModalities"`
	} `json:"generationConfig"`
}

// 2. Add Text to the response struct so we can catch errors
type GeminiImageResponse struct {
	Candidates []struct {
		Content struct {
			Parts []struct {
				Text       string `json:"text,omitempty"`
				InlineData struct {
					MimeType string `json:"mimeType"`
					Data     string `json:"data"`
				} `json:"inlineData,omitempty"`
			} `json:"parts"`
		} `json:"content"`
	} `json:"candidates"`
}

func main() {
	apiKey := os.Getenv("GEMINI_API_KEY")
	if apiKey == "" {
		fmt.Println("Error: GEMINI_API_KEY environment variable is not set.")
		return
	}

	modelName := "gemini-3.1-flash-image-preview"
	url := "https://aiplatform.googleapis.com/v1/publishers/google/models/" + modelName + ":generateContent?key=" + apiKey

	// 3. Explicitly tell the API we want an IMAGE
	reqBody := GeminiImageRequest{
		Contents: []struct {
			Role  string `json:"role"`
			Parts []struct {
				Text string `json:"text"`
			} `json:"parts"`
		}{
			{
				Role: "user",
				Parts: []struct {
					Text string `json:"text"`
				}{
					{Text: "HARU URARA UMA MUSUME PRETTY DERBY WINNING ARIMA KINEN, highly detailed"},
				},
			},
		},
		GenerationConfig: struct {
			ResponseModalities []string `json:"responseModalities"`
		}{
			ResponseModalities: []string{"IMAGE"}, // This forces the image output
		},
	}

	jsonData, _ := json.Marshal(reqBody)

	fmt.Println("Calling Gemini 3.1 Flash Image via Vertex AI...")
	resp, err := http.Post(url, "application/json", bytes.NewBuffer(jsonData))
	if err != nil {
		fmt.Println("Request failed:", err)
		return
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)

	if resp.StatusCode != 200 {
		fmt.Printf("API Error (%d): %s\n", resp.StatusCode, string(body))
		return
	}

	var result GeminiImageResponse
	if err := json.Unmarshal(body, &result); err != nil {
		fmt.Println("Failed to parse JSON:", err)
		return
	}

	if len(result.Candidates) > 0 && len(result.Candidates[0].Content.Parts) > 0 {
		part := result.Candidates[0].Content.Parts[0]

		// 4. Catch the case where it returns text instead of an image
		if part.Text != "" {
			fmt.Println("Model returned text instead of an image:", part.Text)
			return
		}

		base64Data := part.InlineData.Data
		if base64Data == "" {
			fmt.Println("Error: No image data was returned.")
			return
		}

		imgBytes, err := base64.StdEncoding.DecodeString(base64Data)
		if err != nil {
			fmt.Println("Failed to decode base64 image:", err)
			return
		}

		err = os.WriteFile("tavern_map_gemini.png", imgBytes, 0644)
		if err != nil {
			fmt.Println("Failed to save image file:", err)
			return
		}

		fmt.Println("Success! 🗺️ Image saved to your folder as tavern_map_gemini.png")
	} else {
		fmt.Println("No image data returned.")
	}
}
