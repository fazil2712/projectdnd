package main

import (
	"context" // <--- NEW
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"

	// --- NEW IMPORTS FOR GEMINI ---
	"github.com/google/generative-ai-go/genai"
	"google.golang.org/api/option"
)

// --- CONFIGURATION ---
const (
	// Use "gemini-1.5-flash" for the free tier (fast & smart enough).
	// Use "gemini-1.5-pro" if you want higher quality (slower).
	ModelName    = "gemini-3-flash-preview"
	HistoryFile  = "campaign_log.txt"
	RulebookFile = "rules.txt"
	LoreFile     = "lore.txt"
	CharFile     = "character.json"
	Port         = ":8080"

	// PASTE YOUR API KEY HERE
	GeminiAPIKey = "placeholder"
)

// --- DATA STRUCTURES (Unchanged) ---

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
	GP         int            `json:"gp"`
	SP         int            `json:"sp"`
	CP         int            `json:"cp"`
	Attributes map[string]int `json:"attributes"`
	Features   []string       `json:"features"`
	Inventory  []string       `json:"inventory"`
	Spells     []string       `json:"spells"`
}

var xpTable = []int{
	0, 300, 900, 2700, 6500, 14000, 23000, 34000, 48000,
	64000, 85000, 100000, 120000, 140000, 165000, 195000,
	225000, 265000, 305000, 355000,
}

type DiceRollInfo struct {
	Skill       string `json:"skill"`
	DC          int    `json:"dc"`
	DieType     string `json:"die_type"`
	RolledValue int    `json:"rolled_value"`
	Modifier    int    `json:"modifier"`
	Success     bool   `json:"success"`
	Consequence string `json:"consequence"`
}

type GameTurn struct {
	Narrative    string        `json:"narrative"`
	DiceRoll     *DiceRollInfo `json:"dice_roll,omitempty"`
	HPChange     int           `json:"hp_change"`
	XPChange     int           `json:"xp_change"`
	GPChange     int           `json:"gp_change"`
	SPChange     int           `json:"sp_change"`
	CPChange     int           `json:"cp_change"`
	ItemAdded    string        `json:"item_added"`
	ItemRemoved  string        `json:"item_removed"`
	SpellLearned string        `json:"spell_learned"`
	NewLoreItem  string        `json:"new_lore_item"`
}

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
	http.HandleFunc("/get_character", handleGetCharacter)
	http.HandleFunc("/reset", handleReset)
	http.HandleFunc("/get_history", handleGetHistory)

	fmt.Println("--- D&D AI Game Engine Running (Gemini Powered) ---")
	fmt.Printf("Open: http://localhost%s\n", Port)
	log.Fatal(http.ListenAndServe(Port, nil))
}

// --- HANDLERS ---

func handleGetCharacter(w http.ResponseWriter, r *http.Request) {
	sheet := loadCharacter()
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(sheet)
}

func handleCharacterCreation(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var newChar CharacterSheet
	if err := json.NewDecoder(r.Body).Decode(&newChar); err != nil {
		http.Error(w, "Invalid data", http.StatusBadRequest)
		return
	}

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

	if len(newChar.Attributes) == 0 {
		newChar.Attributes = map[string]int{"Str": 8, "Dex": 8, "Con": 8, "Int": 8, "Wis": 8, "Cha": 8}
	}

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

	if newChar.Class == "Fighter" {
		newChar.Inventory = append(newChar.Inventory, "Iron Sword", "Chainmail")
	} else if newChar.Class == "Wizard" {
		newChar.Inventory = append(newChar.Inventory, "Spellbook", "Staff")
	}

	saveCharacter(newChar)
	os.WriteFile(HistoryFile, []byte(""), 0644)
	os.WriteFile(LoreFile, []byte("### KNOWN LORE ###\n"), 0644)

	fmt.Println("New Character Created:", newChar.Name)
	w.WriteHeader(http.StatusOK)
}

// --- UPDATED CHAT HANDLER (THE GEMINI PART) ---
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

	// 2. SETUP GEMINI CLIENT (REPLACING OLLAMA)
	ctx := context.Background()
	client, err := genai.NewClient(ctx, option.WithAPIKey(GeminiAPIKey))
	if err != nil {
		log.Println("Gemini Client Error:", err)
		http.Error(w, "Failed to connect to AI", 500)
		return
	}
	defer client.Close()

	// 3. Configure Model
	model := client.GenerativeModel(ModelName)
	model.ResponseMIMEType = "application/json" // Enable JSON Mode

	// 4. Construct System Prompt
	systemPrompt := fmt.Sprintf(`%s

=== CURRENT CHARACTER STATUS ===
Name: %s | Race: %s | Class: %s
HP: %d/%d | XP: %d/%d 
Currency: %d GP, %d SP, %d CP
Inventory: %v
Spells: %v
Attributes: %v
Features: %v

=== CHARACTER BACKSTORY ===
%s

=== KNOWN LORE & ITEMS ===
%s
`, string(rules), charSheet.Name, charSheet.Race, charSheet.Class,
		charSheet.HP, charSheet.MaxHP, charSheet.XP, charSheet.MaxXP, charSheet.GP, charSheet.SP, charSheet.CP,
		charSheet.Inventory, charSheet.Spells, charSheet.Attributes,
		charSheet.Features,
		charSheet.Backstory,
		string(lore))

	// Set System Prompt
	model.SystemInstruction = genai.NewUserContent(genai.Text(systemPrompt))

	// 5. Build User Message (History + Input)
	userMessage := fmt.Sprintf(`
=== GAME HISTORY ===
%s

=== CURRENT TURN ===
PLAYER: %s`, string(history), playerInput)

	// 6. SEND REQUEST
	resp, err := model.GenerateContent(ctx, genai.Text(userMessage))
	if err != nil {
		log.Println("Gemini API Error:", err)
		http.Error(w, "AI Brain Error: "+err.Error(), 500)
		return
	}

	// 7. Extract Text
	var aiRawText string
	if len(resp.Candidates) > 0 && len(resp.Candidates[0].Content.Parts) > 0 {
		if txt, ok := resp.Candidates[0].Content.Parts[0].(genai.Text); ok {
			aiRawText = string(txt)
		}
	}

	// 8. PARSE & EXECUTE (Your Robust Extractor)
	var turn GameTurn

	// Clean the text just in case
	start := strings.Index(aiRawText, "{")
	end := strings.LastIndex(aiRawText, "}")

	if start != -1 && end != -1 && end > start {
		cleanText := aiRawText[start : end+1]
		if err := json.Unmarshal([]byte(cleanText), &turn); err != nil {
			log.Println("JSON Parse Error:", err)
			turn = GameTurn{Narrative: aiRawText} // Fallback
		}
	} else {
		log.Println("No JSON found. Raw:", aiRawText)
		turn = GameTurn{Narrative: aiRawText}
	}

	// --- PHYSICS ENGINE & STATE UPDATES (Unchanged) ---

	if turn.DiceRoll != nil {
		total := turn.DiceRoll.RolledValue + turn.DiceRoll.Modifier
		calculatedSuccess := total >= turn.DiceRoll.DC
		turn.DiceRoll.Success = calculatedSuccess
	}

	// Construct Log
	// --- CONSTRUCT SYSTEM LOG (The "Receipt") ---
	fullTurnLog := turn.Narrative

	// 1. Log Dice Rolls
	if turn.DiceRoll != nil {
		outcome := "Failure"
		if turn.DiceRoll.Success {
			outcome = "Success"
		}
		fullTurnLog += fmt.Sprintf("\n[SYSTEM] 🎲 %s Check (DC %d). Roll: %d. Result: %s.",
			turn.DiceRoll.Skill, turn.DiceRoll.DC, turn.DiceRoll.RolledValue, outcome)
		fullTurnLog += " " + turn.DiceRoll.Consequence
	}

	// 2. Log State Changes (The Fix for your Bug)
	// We append these to the log so the AI remembers "Oh, I already gave him that."
	changes := []string{}
	if turn.GPChange != 0 {
		changes = append(changes, fmt.Sprintf("%+d GP", turn.GPChange))
	}
	if turn.SPChange != 0 {
		changes = append(changes, fmt.Sprintf("%+d SP", turn.SPChange))
	}
	if turn.CPChange != 0 {
		changes = append(changes, fmt.Sprintf("%+d CP", turn.CPChange))
	}
	if turn.XPChange != 0 {
		changes = append(changes, fmt.Sprintf("%+d XP", turn.XPChange))
	}
	if turn.ItemAdded != "" {
		changes = append(changes, fmt.Sprintf("Added Item: %s", turn.ItemAdded))
	}
	if turn.ItemRemoved != "" {
		changes = append(changes, fmt.Sprintf("Removed Item: %s", turn.ItemRemoved))
	}

	if len(changes) > 0 {
		fullTurnLog += fmt.Sprintf("\n[SYSTEM] 📝 Updates: %s", strings.Join(changes, ", "))
	}

	// Apply Changes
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

	if turn.XPChange != 0 {
		charSheet.XP += turn.XPChange
		for charSheet.Level < 20 && charSheet.XP >= charSheet.MaxXP {
			charSheet.Level++
			if charSheet.Level < len(xpTable) {
				charSheet.MaxXP = xpTable[charSheet.Level]
			}
			conScore := charSheet.Attributes["Con"]
			conMod := (conScore - 10) / 2
			hpGain := 5 + conMod
			if hpGain < 1 {
				hpGain = 1
			}
			charSheet.MaxHP += hpGain
			charSheet.HP += hpGain
		}
	}

	if turn.ItemAdded != "" {
		charSheet.Inventory = append(charSheet.Inventory, turn.ItemAdded)
	}
	if turn.ItemRemoved != "" {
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

	// SAVE & RESPOND
	saveCharacter(charSheet)

	newEntry := fmt.Sprintf("PLAYER: %s\nGM: %s\n", playerInput, fullTurnLog)
	appendToFile(HistoryFile, newEntry)

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(ChatResponse{Turn: turn})
}

// --- FILE HELPERS (Unchanged) ---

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
	os.Remove(CharFile)
	os.WriteFile(HistoryFile, []byte(""), 0644)
	os.WriteFile(LoreFile, []byte("### KNOWN LORE ###\n"), 0644)
	fmt.Println("--- GAME RESET: All files wiped ---")
	w.WriteHeader(http.StatusOK)
}

func handleGetHistory(w http.ResponseWriter, r *http.Request) {
	data, err := os.ReadFile(HistoryFile)
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"response": ""}`))
		return
	}
	response := struct {
		Response string `json:"response"`
	}{
		Response: string(data),
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(response)
}
