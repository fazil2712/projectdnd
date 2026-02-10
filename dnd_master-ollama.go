package main

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"

	"github.com/ollama/ollama/api"
)

// --- CONFIGURATION ---
const (
	ModelName    = "gemini-3-flash-preview:cloud" // Make sure this matches exactly what you pulled
	HistoryFile  = "campaign_log.txt"
	RulebookFile = "rules.txt"
	LoreFile     = "lore.txt"
	CharFile     = "character.json"
	Port         = ":8080"
)

// --- DATA STRUCTURES ---

// 1. The Character Sheet (Database)
type CharacterSheet struct {
	Name       string         `json:"name"`
	Race       string         `json:"race"`
	Class      string         `json:"class"`
	Backstory  string         `json:"backstory"`
	Level      int            `json:"level"`
	XP         int            `json:"xp"`
	MaxXP      int            `json:"max_xp"`
	HP         int            `json:"hp"`
	MaxHP      int            `json:"max_hp"`
	GP         int            `json:"gp"` // Gold Pieces
	SP         int            `json:"sp"` // Silver Pieces
	CP         int            `json:"cp"` // Copper Pieces
	Attributes map[string]int `json:"attributes"`
	Features   []string       `json:"features"`
	Inventory  []string       `json:"inventory"`
	Spells     []string       `json:"spells"`
}

// Standard D&D 5e XP Thresholds (Level 1 to 20)
var xpTable = []int{
	0, 300, 900, 2700, 6500, 14000, 23000, 34000, 48000,
	64000, 85000, 100000, 120000, 140000, 165000, 195000,
	225000, 265000, 305000, 355000,
}

// NEW: Struct for the Dice Roll info block
type DiceRollInfo struct {
	Skill       string `json:"skill"`        // e.g., "Persuasion"
	DC          int    `json:"dc"`           // e.g., 15
	DieType     string `json:"die_type"`     // e.g., "1d20"
	RolledValue int    `json:"rolled_value"` // The NATURAL roll (1-20)
	Modifier    int    `json:"modifier"`     // NEW: The bonus added (e.g. +3)
	Success     bool   `json:"success"`      // Did (RolledValue + Modifier) >= DC?
	Consequence string `json:"consequence"`  // The narrative outcome
}

// UPDATED: The AI Response (The Update Packet)
type GameTurn struct {
	Narrative string `json:"narrative"` // The setup text BEFORE the roll

	// The new field for the dice roll (pointer so it can be nil/null)
	DiceRoll *DiceRollInfo `json:"dice_roll,omitempty"`

	// State Changes (Keep these as they are)
	HPChange     int    `json:"hp_change"`
	XPChange     int    `json:"xp_change"`
	GPChange     int    `json:"gp_change"`
	SPChange     int    `json:"sp_change"`
	CPChange     int    `json:"cp_change"`
	ItemAdded    string `json:"item_added"`
	ItemRemoved  string `json:"item_removed"`
	SpellLearned string `json:"spell_learned"`
	NewLoreItem  string `json:"new_lore_item"`
}

// 3. Web Requests
type ChatRequest struct {
	Message string `json:"message"`
}
type ChatResponse struct {
	Turn GameTurn `json:"turn"`
}

func main() {
	initFiles()

	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, "index.html")
	})

	http.HandleFunc("/chat", handleChat)
	http.HandleFunc("/create_character", handleCharacterCreation)

	// --- NEW ENDPOINT ---
	http.HandleFunc("/get_character", handleGetCharacter)

	// --- NEW ROUTE ---
	http.HandleFunc("/reset", handleReset)

	// ... existing routes ...
	http.HandleFunc("/get_history", handleGetHistory) // <--- Add this

	fmt.Println("--- D&D AI Game Engine Running ---")
	fmt.Printf("Open: http://localhost%s\n", Port)
	log.Fatal(http.ListenAndServe(Port, nil))
}

// --- NEW FUNCTION AT THE BOTTOM ---
func handleGetCharacter(w http.ResponseWriter, r *http.Request) {
	// Just read the file and send it to the browser
	sheet := loadCharacter()
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(sheet)
}

// --- NEW FUNCTION: HANDLES CHARACTER CREATION ---
func handleCharacterCreation(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	// 1. Decode the Form Data (Name, Race, Class)
	var newChar CharacterSheet
	if err := json.NewDecoder(r.Body).Decode(&newChar); err != nil {
		http.Error(w, "Invalid data", http.StatusBadRequest)
		return
	}

	// 2. Set Default Stats
	newChar.Level = 1
	newChar.HP = 10
	newChar.MaxHP = 10
	newChar.XP = 0
	newChar.MaxXP = 300
	newChar.Inventory = []string{}
	newChar.Features = []string{}
	newChar.GP = 10
	newChar.SP = 10
	newChar.CP = 10

	// --- UPDATED ATTRIBUTE LOGIC ---
	// Use the stats sent by the frontend (Point Buy).
	// If something went wrong and they are missing, default to 8s.
	if len(newChar.Attributes) == 0 {
		newChar.Attributes = map[string]int{"Str": 8, "Dex": 8, "Con": 8, "Int": 8, "Wis": 8, "Cha": 8}
	}
	// -------------------------------

	// --- RACE TRAITS (The "Lazy" Way) ---
	// We don't code the rules; we just tag the character.
	switch newChar.Race {
	case "Elf":
		newChar.Features = append(newChar.Features, "Darkvision", "Fey Ancestry", "Trance")
	case "Dwarf":
		newChar.Features = append(newChar.Features, "Darkvision", "Dwarven Resilience", "Stonecunning")
	case "Orc":
		newChar.Features = append(newChar.Features, "Darkvision", "Relentless Endurance", "Savage Attacks")
	case "DragonBorn":
		newChar.Features = append(newChar.Features, "Breath Weapon (Fire)", "Damage Resistance (Fire)")
	case "Gnome":
		newChar.Features = append(newChar.Features, "Darkvision", "Gnome Cunning")
	}

	// Optional: Add class-specific gear logic here
	if newChar.Class == "Fighter" {
		newChar.Inventory = append(newChar.Inventory, "Iron Sword", "Chainmail")
	} else if newChar.Class == "Wizard" {
		newChar.Inventory = append(newChar.Inventory, "Spellbook", "Staff")
	}

	// 3. Save to File
	saveCharacter(newChar)

	// 4. Reset the Game Log (New Character = New Story)
	os.WriteFile(HistoryFile, []byte(""), 0644)
	os.WriteFile(LoreFile, []byte("### KNOWN LORE ###\n"), 0644)

	fmt.Println("New Character Created:", newChar.Name)
	w.WriteHeader(http.StatusOK)
}

func handleChat(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req ChatRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	playerInput := req.Message

	// 1. Load All Context
	rules, _ := os.ReadFile(RulebookFile)
	history, _ := os.ReadFile(HistoryFile)
	lore, _ := os.ReadFile(LoreFile)
	charSheet := loadCharacter()

	// 2. Setup AI Client
	client, err := api.ClientFromEnvironment()
	if err != nil {
		log.Println("Error:", err)
		http.Error(w, "AI Brain missing", 500)
		return
	}

	// 3. Construct System Prompt (With Live Stats & Backstory)
	systemPrompt := fmt.Sprintf(`%s

=== CURRENT CHARACTER STATUS ===
Name: %s | Race: %s | Class: %s
HP: %d/%d | XP: %d/%d 
Currency: %d GP, %d SP, %d CP
Inventory: %v
Spells: %v
Attributes: %v
Features: %v  <-- ADD THIS LINE

=== CHARACTER BACKSTORY ===
%s

=== KNOWN LORE & ITEMS ===
%s
`, string(rules), charSheet.Name, charSheet.Race, charSheet.Class,
		charSheet.HP, charSheet.MaxHP, charSheet.XP, charSheet.MaxXP, charSheet.GP, charSheet.SP, charSheet.CP,
		charSheet.Inventory, charSheet.Spells, charSheet.Attributes,
		charSheet.Backstory, charSheet.Features,
		string(lore))
	// 4. Build Messages
	messages := []api.Message{
		{Role: "system", Content: systemPrompt},
		{
			Role: "user",
			Content: fmt.Sprintf(`
=== GAME HISTORY ===
%s

=== CURRENT TURN ===
PLAYER: %s`, string(history), playerInput),
		},
	}

	// 5. Send Request (JSON Mode Enabled)
	ctx := r.Context()
	chatReq := &api.ChatRequest{
		Model:    ModelName,
		Messages: messages,
		Format:   json.RawMessage([]byte(`"json"`)), // Fixed formatting line
		Stream:   new(bool),
		//KeepAlive: &api.Duration{Duration: 20 * time.Minute}, // only for local models
		Options: map[string]interface{}{
			"num_ctx":     131072,
			"temperature": 0.7,
		},
	}
	*chatReq.Stream = false

	var aiRawText string
	err = client.Chat(ctx, chatReq, func(resp api.ChatResponse) error {
		aiRawText = resp.Message.Content
		return nil
	})

	if err != nil {
		log.Println("Ollama Error:", err)
		http.Error(w, "AI Error", 500)
		return
	}

	// ... inside handleChat(), replace the section from "// 6. PARSE & EXECUTE" down to the end of the function with this: ...

	// 6. PARSE & EXECUTE
	var turn GameTurn

	// --- NEW: ROBUST JSON EXTRACTOR ---
	// The AI likes to add filler text like "Here is the JSON:" or markdown.
	// We ignore all of that by finding the first '{' and the last '}'.
	start := strings.Index(aiRawText, "{")
	end := strings.LastIndex(aiRawText, "}")

	if start != -1 && end != -1 && end > start {
		// We found a valid JSON object wrapper
		cleanText := aiRawText[start : end+1]

		if err := json.Unmarshal([]byte(cleanText), &turn); err != nil {
			log.Println("JSON Parse Error on Cleaned Text:", err)
			log.Println("Cleaned Text was:", cleanText)
			// Fallback: Show raw text so we know what happened
			turn = GameTurn{Narrative: aiRawText}
		}
	} else {
		// No JSON brackets found at all
		log.Println("No JSON object found in response.")
		turn = GameTurn{Narrative: aiRawText}
	}
	// --- END EXTRACTOR ---

	// --- PHYSICS ENGINE MATH CHECK ---
	// (This part remains the same)
	if turn.DiceRoll != nil {
		total := turn.DiceRoll.RolledValue + turn.DiceRoll.Modifier
		calculatedSuccess := total >= turn.DiceRoll.DC
		turn.DiceRoll.Success = calculatedSuccess
	}

	// ... continue to logging logic ...

	// --- IMPORTANT: Construct the full narrative for the server-side log ---
	// We must log the setup, the roll outcome, and the consequence so the
	// history file makes sense when read back later.
	fullTurnLog := turn.Narrative
	if turn.DiceRoll != nil {
		outcome := "Failure"
		if turn.DiceRoll.Success {
			outcome = "Success"
		}
		// Create a formatted system message for the roll
		rollLog := fmt.Sprintf("\n[SYSTEM] %s Check (DC %d). Rolled %s = %d. Outcome: %s.\n",
			turn.DiceRoll.Skill, turn.DiceRoll.DC, turn.DiceRoll.DieType, turn.DiceRoll.RolledValue, outcome)

		// Append the roll summary and the consequence narrative
		fullTurnLog += rollLog + turn.DiceRoll.Consequence
	}

	// --- State Updates ---
	if turn.HPChange != 0 {
		charSheet.HP += turn.HPChange
	}
	if turn.GPChange != 0 {
		charSheet.GP += turn.GPChange
	}
	if turn.SPChange != 0 {
		charSheet.SP += turn.SPChange
	}
	if turn.CPChange != 0 {
		charSheet.CP += turn.CPChange
	}
	// ... inside handleChat ...

	// 1. Apply XP Change
	if turn.XPChange != 0 {
		charSheet.XP += turn.XPChange

		// LEVEL UP CHECK
		// While XP is greater than the requirement for the NEXT level...
		// Note: We use 'Level' as the index.
		// Example: Level 1 (Index 1 in generic terms) needs table[1] (300) to reach Level 2.
		for charSheet.Level < 20 && charSheet.XP >= charSheet.MaxXP {
			charSheet.Level++

			// Set new XP Milestone
			// If we just hit Level 2, the next goal is table[2] (900)
			if charSheet.Level < len(xpTable) {
				charSheet.MaxXP = xpTable[charSheet.Level]
			}

			// Increase Max HP (Standard Rule: Average + Con Mod)
			// Using simplified 'Average d8' (5) + Con Mod for robustness
			conScore := charSheet.Attributes["Con"]
			conMod := (conScore - 10) / 2
			hpGain := 5 + conMod
			if hpGain < 1 {
				hpGain = 1
			} // Minimum 1

			charSheet.MaxHP += hpGain
			charSheet.HP += hpGain // Heal the amount gained

			// Optional: Notify the logs
			// logic to append a "LEVEL UP!" message to history could go here,
			// but the UI updating is the most important part.
		}
	}

	// ... rest of state updates ...
	if turn.ItemAdded != "" {
		charSheet.Inventory = append(charSheet.Inventory, turn.ItemAdded)
	}
	if turn.ItemRemoved != "" {
		// Simple item removal logic
		for i, item := range charSheet.Inventory {
			if item == turn.ItemRemoved {
				charSheet.Inventory = append(charSheet.Inventory[:i], charSheet.Inventory[i+1:]...)
				break
			}
		}
	}

	if turn.SpellLearned != "" {
		charSheet.Spells = append(charSheet.Spells, turn.SpellLearned)
	}

	if turn.NewLoreItem != "" {
		appendToFile(LoreFile, "- "+turn.NewLoreItem+"\n")
	}

	// 7. SAVE EVERYTHING
	saveCharacter(charSheet)

	// Log the COMPLETE narrative to history
	newEntry := fmt.Sprintf("PLAYER: %s\nGM: %s\n", playerInput, fullTurnLog)
	appendToFile(HistoryFile, newEntry)

	// Send the structured GameTurn object to the frontend
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(ChatResponse{Turn: turn})

}

// --- FILE HELPERS ---

func initFiles() {
	if _, err := os.Stat(HistoryFile); os.IsNotExist(err) {
		os.WriteFile(HistoryFile, []byte(""), 0644)
	}
	if _, err := os.Stat(RulebookFile); os.IsNotExist(err) {
		os.WriteFile(RulebookFile, []byte("SYSTEM: You are a D&D 5e DM."), 0644)
	}
	if _, err := os.Stat(LoreFile); os.IsNotExist(err) {
		os.WriteFile(LoreFile, []byte("### KNOWN LORE ###\n"), 0644)
	}
}

func loadCharacter() CharacterSheet {
	data, err := os.ReadFile(CharFile)
	if err != nil {
		return CharacterSheet{
			Name:       "Unknown",
			HP:         10,
			MaxHP:      10,
			XP:         0,
			MaxXP:      300,
			Attributes: map[string]int{"Str": 10, "Dex": 10, "Int": 10, "Wis": 10, "Con": 10, "Cha": 10},
			Inventory:  []string{},
			Spells:     []string{},
		}
	}
	var sheet CharacterSheet
	json.Unmarshal(data, &sheet)
	return sheet
}

func saveCharacter(sheet CharacterSheet) {
	data, _ := json.MarshalIndent(sheet, "", "  ")
	os.WriteFile(CharFile, data, 0644)
}

func appendToFile(filename, text string) {
	f, err := os.OpenFile(filename, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		return
	}
	defer f.Close()
	f.WriteString(text)
}

func handleReset(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	// 1. Delete the Character File
	os.Remove(CharFile)

	// 2. Wipe the History Log
	os.WriteFile(HistoryFile, []byte(""), 0644)

	// 3. Reset Lore to default header
	os.WriteFile(LoreFile, []byte("### KNOWN LORE ###\n"), 0644)

	fmt.Println("--- GAME RESET: All files wiped ---")
	w.WriteHeader(http.StatusOK)
}

func handleGetHistory(w http.ResponseWriter, r *http.Request) {
	data, err := os.ReadFile(HistoryFile)
	if err != nil {
		// If no history, return empty JSON
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"response": ""}`))
		return
	}

	// FIX: Use an anonymous struct here that matches what the frontend expects.
	// The frontend looks for "data.response", so we map it here manually.
	response := struct {
		Response string `json:"response"`
	}{
		Response: string(data),
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(response)
}
