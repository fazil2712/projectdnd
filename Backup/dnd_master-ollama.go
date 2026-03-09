package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/ioutil"
	"log"
	"math/rand"
	"net/http"
	"os"
	"strings"
	"time"
)

// --- CONFIGURATION ---
const (
	ModelName      = "gemini-3-flash-preview:cloud" // Change if using mistral, deepseek-r1, etc.
	OllamaURL      = "http://localhost:11434/api/generate"
	HistoryFile    = "campaign_log.txt"
	RulebookFile   = "rules.txt"
	LoreFile       = "lore.txt"
	CharFile       = "character.json"
	SpellsFile     = "spells.json"
	Port           = ":8080"
	SummaryFile    = "memory_summary.txt" // AI's Long Term Memory
	RecentLogFile  = "memory_recent.txt"  // AI's Short Term Memory (Active Context)
	MaxRecentTurns = 10                   // Limit before we summarize
)

// --- DATA STRUCTURES ---

type CharacterSheet struct {
	Name            string         `json:"name"`
	AC              int            `json:"ac"`
	Race            string         `json:"race"`
	Class           string         `json:"class"`
	Backstory       string         `json:"backstory"`
	WorldSetting    string         `json:"world_setting"`
	Level           int            `json:"level"`
	XP              int            `json:"xp"`
	MaxXP           int            `json:"max_xp"`
	HP              int            `json:"hp"`
	MaxHP           int            `json:"max_hp"`
	GP              int            `json:"gp"`
	SP              int            `json:"sp"`
	CP              int            `json:"cp"`
	AttributePoints int            `json:"attribute_points"`
	Attributes      map[string]int `json:"attributes"`
	Features        []string       `json:"features"`
	Proficiencies   []string       `json:"proficiencies"`
	Weapons         []Weapon       `json:"weapons"`
	Armors          []Armor        `json:"armors"`
	Inventory       []string       `json:"inventory"`
	Spells          []string       `json:"spells"`
	SlotsUsed       map[string]int `json:"slots_used"` // <--- NEW: Track used slots
}

type SpellDef struct {
	Name                string   `json:"name"`
	QuickDescription    string   `json:"quick_description"`
	DetailedDescription string   `json:"detailed_description"`
	Level               int      `json:"level"`
	ClassRequirement    []string `json:"class_requirement"`
}

type SpellLimits struct {
	MaxCantrips int            `json:"max_cantrips"`
	MaxSpells   int            `json:"max_spells"`
	Slots       map[string]int `json:"slots"`
}

type Weapon struct {
	Name       string   `json:"name"`
	Damage     string   `json:"damage"`
	DamageType string   `json:"damage_type"`
	Properties []string `json:"properties"`
}

type Armor struct {
	Name                string `json:"name"`
	Type                string `json:"type"` // "Light", "Medium", "Heavy", "Shield"
	BaseAC              int    `json:"base_ac"`
	Equipped            bool   `json:"equipped"` // Track if it's being worn
	StealthDisadvantage bool   `json:"stealth_disadvantage"`
}

var xpTable = []int{
	0, 300, 900, 2700, 6500, 14000, 23000, 34000, 48000,
	64000, 85000, 100000, 120000, 140000, 165000, 195000,
	225000, 265000, 305000, 355000,
}

type DiceRollInfo struct {
	Source      string `json:"source"`
	Skill       string `json:"skill"`
	DC          int    `json:"dc"`
	DieType     string `json:"die_type"`
	RolledValue int    `json:"rolled_value"`
	Modifier    int    `json:"modifier"`
	Success     bool   `json:"success"`
	Consequence string `json:"consequence"`

	// COMBAT FIELDS
	DamageDie  string `json:"damage_die"`
	DamageType string `json:"damage_type"`
	AmmoItem   string `json:"ammo_item"`
}

type GameTurn struct {
	Narrative      string        `json:"narrative"`
	DiceRoll       *DiceRollInfo `json:"dice_roll,omitempty"`
	HPChange       int           `json:"hp_change"`
	XPChange       int           `json:"xp_change"`
	GPChange       int           `json:"gp_change"`
	SPChange       int           `json:"sp_change"`
	CPChange       int           `json:"cp_change"`
	ItemAdded      string        `json:"item_added"`
	ItemRemoved    string        `json:"item_removed"`
	AddedWeapon    *Weapon       `json:"added_weapon"`
	AddedArmor     *Armor        `json:"added_armor"`
	SpellLearned   string        `json:"spell_learned"`
	NewLoreItem    string        `json:"new_lore_item"`
	SpellLevelUsed int           `json:"spell_level_used"`
	ShortRest      bool          `json:"short_rest"`
	LongRest       bool          `json:"long_rest"`
}

type OllamaRequest struct {
	Model  string `json:"model"`
	Prompt string `json:"prompt"`
	Format string `json:"format"`
	Stream bool   `json:"stream"`
}

type OllamaResponse struct {
	Response string `json:"response"`
}

type ChatRequest struct {
	Message string `json:"message"`
}
type ChatResponse struct {
	Turn GameTurn `json:"turn"`
}

func main() {
	rand.Seed(time.Now().UnixNano())
	initFiles()

	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, "index.html")
	})

	http.HandleFunc("/chat", handleChat)
	http.HandleFunc("/create_character", handleCharacterCreation)
	http.HandleFunc("/get_character", handleGetCharacter)
	http.HandleFunc("/reset", handleReset)
	http.HandleFunc("/get_history", handleGetHistory)
	http.HandleFunc("/update_attributes", handleUpdateAttributes)
	http.HandleFunc("/toggle_armor", handleToggleArmor)
	http.HandleFunc("/get_spells", handleGetSpells)
	http.HandleFunc("/learn_spell", handleLearnSpell)

	fmt.Println("--- D&D AI Game Engine Running (Ollama Powered) ---")
	fmt.Printf("Ensure Ollama is running: 'ollama run %s'\n", ModelName)
	fmt.Printf("Open: http://localhost%s\n", Port)
	log.Fatal(http.ListenAndServe(Port, nil))
}

// --- HANDLERS ---

func handleGetCharacter(w http.ResponseWriter, r *http.Request) {
	sheet := loadCharacter()
	limits := calculateSpellLimits(&sheet)

	// Create a combined struct to send to the UI without saving to file
	type UIResponse struct {
		CharacterSheet
		MagicLimits SpellLimits `json:"magic_limits"`
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(UIResponse{CharacterSheet: sheet, MagicLimits: limits})
}

func handleGetSpells(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(loadSpellDatabase())
}

func handleLearnSpell(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
	}
	json.NewDecoder(r.Body).Decode(&req)

	charSheet := loadCharacter()
	alreadyKnows := false
	for _, s := range charSheet.Spells {
		if s == req.Name {
			alreadyKnows = true
			break
		}
	}
	if !alreadyKnows {
		charSheet.Spells = append(charSheet.Spells, req.Name)
		saveCharacter(charSheet)
	}
	w.WriteHeader(http.StatusOK)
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

	// Default Setup
	newChar.Level = 1
	newChar.XP = 0
	newChar.MaxXP = 300
	newChar.Inventory = []string{}
	newChar.Features = []string{}
	newChar.Proficiencies = []string{}
	newChar.SlotsUsed = make(map[string]int) // <--- Initialize Spell Slots
	newChar.GP = 10
	newChar.SP = 10
	newChar.CP = 10

	if len(newChar.Attributes) == 0 {
		newChar.Attributes = map[string]int{"Str": 8, "Dex": 8, "Con": 8, "Int": 8, "Wis": 8, "Cha": 8}
	}

	// Race Features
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

	// HP Calc
	hitDie := getHitDie(newChar.Class)
	conScore := newChar.Attributes["Con"]
	conMod := getModifier(conScore)

	newChar.MaxHP = hitDie + conMod
	newChar.HP = newChar.MaxHP

	// Starter Gear, SKILLS, WEAPONS & ARMOR
	newChar.Weapons = []Weapon{}
	newChar.Armors = []Armor{}

	switch newChar.Class {
	case "Fighter":
		newChar.Weapons = append(newChar.Weapons, Weapon{Name: "Longsword", Damage: "1d8", DamageType: "slashing", Properties: []string{"versatile"}}, Weapon{Name: "Light Crossbow", Damage: "1d8", DamageType: "piercing", Properties: []string{"ammunition", "range", "loading", "two-handed"}})
		newChar.Armors = append(newChar.Armors, Armor{Name: "Chainmail", Type: "Heavy", BaseAC: 16, StealthDisadvantage: true, Equipped: true}, Armor{Name: "Wooden Shield", Type: "Shield", BaseAC: 2, StealthDisadvantage: false, Equipped: true})
		newChar.Inventory = append(newChar.Inventory, "20 bolts")
		newChar.Proficiencies = append(newChar.Proficiencies, "Athletics", "Survival")
	case "Wizard":
		newChar.Weapons = append(newChar.Weapons, Weapon{Name: "Quarterstaff", Damage: "1d6", DamageType: "bludgeoning", Properties: []string{"versatile"}})
		newChar.Inventory = append(newChar.Inventory, "Spellbook", "component pouch", "scholar's pack")
		newChar.Proficiencies = append(newChar.Proficiencies, "Arcana", "History")
	case "Rogue":
		newChar.Weapons = append(newChar.Weapons, Weapon{Name: "Shortsword", Damage: "1d6", DamageType: "piercing", Properties: []string{"finesse", "light"}}, Weapon{Name: "Dagger", Damage: "1d4", DamageType: "piercing", Properties: []string{"finesse", "light", "thrown"}}, Weapon{Name: "Shortbow", Damage: "1d6", DamageType: "piercing", Properties: []string{"ammunition", "range", "two-handed"}})
		newChar.Armors = append(newChar.Armors, Armor{Name: "Leather Armor", Type: "Light", BaseAC: 11, StealthDisadvantage: false, Equipped: true})
		newChar.Inventory = append(newChar.Inventory, "quiver of 20 arrows", "thieves' tools")
		newChar.Proficiencies = append(newChar.Proficiencies, "Stealth", "Acrobatics", "Sleight of Hand")
	case "Cleric":
		newChar.Weapons = append(newChar.Weapons, Weapon{Name: "Mace", Damage: "1d6", DamageType: "bludgeoning", Properties: []string{}})
		newChar.Armors = append(newChar.Armors, Armor{Name: "Scale Mail", Type: "Medium", BaseAC: 14, StealthDisadvantage: true, Equipped: true}, Armor{Name: "Wooden Shield", Type: "Shield", BaseAC: 2, StealthDisadvantage: false, Equipped: true})
		newChar.Inventory = append(newChar.Inventory, "holy symbol")
		newChar.Proficiencies = append(newChar.Proficiencies, "Religion", "Medicine")
	case "Warlock":
		newChar.Weapons = append(newChar.Weapons,
			Weapon{Name: "Dagger", Damage: "1d4", DamageType: "piercing", Properties: []string{"finesse", "light", "thrown"}},
			Weapon{Name: "Light Crossbow", Damage: "1d8", DamageType: "piercing", Properties: []string{"ammunition", "range", "loading", "two-handed"}},
		)
		newChar.Armors = append(newChar.Armors,
			Armor{Name: "Leather Armor", Type: "Light", BaseAC: 11, StealthDisadvantage: false, Equipped: true},
		)
		newChar.Inventory = append(newChar.Inventory, "arcane focus", "scholar's pack", "20 bolts")
		newChar.Proficiencies = append(newChar.Proficiencies, "Arcana", "Intimidation")
		if newChar.Attributes["Cha"] < 14 {
			newChar.Attributes["Cha"] = 15 // Boost if using default stats
		}
	}

	updateAC(&newChar)

	saveCharacter(newChar)
	os.WriteFile(HistoryFile, []byte(""), 0644)
	os.WriteFile(LoreFile, []byte("### KNOWN LORE ###\n"), 0644)

	fmt.Println("New Character Created:", newChar.Name)
	w.WriteHeader(http.StatusOK)
}

// --- MAIN CHAT HANDLER (OLLAMA VERSION) ---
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

	// 1. Load Context
	rules, _ := os.ReadFile(RulebookFile)
	//history, _ := os.ReadFile(HistoryFile)
	summaryData, _ := os.ReadFile("memory_summary.txt")
	recentData, _ := os.ReadFile("memory_recent.txt")

	// We combine them: Summary first (Context), then Recent (Immediate Action)
	combinedHistory := fmt.Sprintf("=== PREVIOUS STORY SUMMARY ===\n%s\n\n=== RECENT EVENTS (Focus on this) ===\n%s",
		string(summaryData), string(recentData))
	lore, _ := os.ReadFile(LoreFile)
	charSheet := loadCharacter()

	// 1.5 Format Equipment for AI Readability
	armorDetails := ""
	for _, a := range charSheet.Armors {
		status := "Unequipped"
		if a.Equipped {
			status = "EQUIPPED"
		}
		armorDetails += fmt.Sprintf("- %s (Base AC %d) [%s]\n", a.Name, a.BaseAC, status)
	}
	if armorDetails == "" {
		armorDetails = "None\n"
	}

	weaponDetails := ""
	for _, w := range charSheet.Weapons {
		weaponDetails += fmt.Sprintf("- %s (%s %s)\n", w.Name, w.Damage, w.DamageType)
	}
	if weaponDetails == "" {
		weaponDetails = "None\n"
	}

	spellDB := loadSpellDatabase()
	spellDetails := ""
	for _, knownSpellName := range charSheet.Spells {
		for _, dbSpell := range spellDB {
			if strings.EqualFold(knownSpellName, dbSpell.Name) {
				spellType := "Cantrip"
				if dbSpell.Level > 0 {
					spellType = fmt.Sprintf("Level %d", dbSpell.Level)
				}
				spellDetails += fmt.Sprintf("- %s (%s): %s\n", dbSpell.Name, spellType, dbSpell.DetailedDescription)
				break
			}
		}
	}
	if spellDetails == "" {
		spellDetails = "None\n"
	}

	// --- NEW: CALCULATE & INJECT SPELL SLOT STATUS ---
	limits := calculateSpellLimits(&charSheet)
	spellSlotStatus := "Spell Slots Available:\n"
	if len(limits.Slots) > 0 {
		hasSlots := false
		// Try to print in standard order 1-9
		for i := 1; i <= 9; i++ {
			key := fmt.Sprintf("Level %d", i)
			// Also check for Warlock Pact slots roughly
			if strings.EqualFold(charSheet.Class, "Warlock") {
				// Warlock handling is tricky because the map key changes based on level
				// We will rely on the Fallback below for Warlocks or just iterate the map
				break
			}

			if max, exists := limits.Slots[key]; exists {
				used := charSheet.SlotsUsed[key]
				remaining := max - used
				if remaining < 0 {
					remaining = 0
				}
				spellSlotStatus += fmt.Sprintf("- %s: %d / %d\n", key, remaining, max)
				hasSlots = true
			}
		}

		// Fallback Loop (For Warlocks or mixed keys)
		if !hasSlots || strings.EqualFold(charSheet.Class, "Warlock") {
			// Clear it and rebuild from map iteration if standard loop failed
			if strings.EqualFold(charSheet.Class, "Warlock") {
				spellSlotStatus = "Spell Slots Available:\n"
			}
			for k, max := range limits.Slots {
				// If we already added it in the loop above, skip (simple duplicate check)
				if !strings.Contains(spellSlotStatus, k+":") {
					used := charSheet.SlotsUsed[k]
					remaining := max - used
					if remaining < 0 {
						remaining = 0
					}
					spellSlotStatus += fmt.Sprintf("- %s: %d / %d\n", k, remaining, max)
				}
			}
		}
	} else {
		spellSlotStatus = "None (Cantrips Only)\n"
	}
	// -------------------------------------------------

	// 2. Build the "Mega-Prompt" for Ollama
	fullPrompt := fmt.Sprintf(`%s

=== WORLD SETTING ===
%s
=== CHARACTER BACKSTORY ===
%s

=== KNOWN LORE & ITEMS ===
%s

=== GAME HISTORY ===
%s

=== CURRENT CHARACTER STATUS (READ THIS CAREFULLY) ===
Name: %s | Race: %s | Class: %s
HP: %d/%d | XP: %d/%d 
AC: %d
Currency: %d GP, %d SP, %d CP
Weapons: 
%s
Armors: 
%s
Inventory: %v
Spells: %v
%s
Attributes: %v
Features: %v
Proficiencies: %v

=== CURRENT TURN ===
PLAYER: %s
`, string(rules),
		charSheet.WorldSetting,
		charSheet.Backstory,
		string(lore),
		string(combinedHistory),
		charSheet.Name, charSheet.Race, charSheet.Class,
		charSheet.HP, charSheet.MaxHP, charSheet.XP, charSheet.MaxXP, charSheet.AC,
		charSheet.GP, charSheet.SP, charSheet.CP,
		weaponDetails, armorDetails, charSheet.Inventory, charSheet.Spells,
		spellSlotStatus, // <--- INJECTED HERE
		charSheet.Attributes,
		charSheet.Features, charSheet.Proficiencies,
		playerInput)

	// 3. Prepare Request to Ollama
	ollamaReq := OllamaRequest{
		Model:  ModelName,
		Prompt: fullPrompt,
		Format: "json",
		Stream: false,
	}
	jsonData, _ := json.Marshal(ollamaReq)

	// 4. Send to Ollama
	resp, err := http.Post(OllamaURL, "application/json", bytes.NewBuffer(jsonData))
	if err != nil {
		log.Println("Ollama Connection Error:", err)
		http.Error(w, "Is Ollama running? "+err.Error(), 500)
		return
	}
	defer resp.Body.Close()

	body, _ := ioutil.ReadAll(resp.Body)
	var ollamaResp OllamaResponse
	json.Unmarshal(body, &ollamaResp)
	aiRawText := ollamaResp.Response

	// 5. PARSE JSON (Robust)
	var turn GameTurn
	start := strings.Index(aiRawText, "{")
	end := strings.LastIndex(aiRawText, "}")

	if start != -1 && end != -1 && end > start {
		cleanText := aiRawText[start : end+1]
		if err := json.Unmarshal([]byte(cleanText), &turn); err != nil {
			log.Println("JSON Parse Error:", err)
			turn = GameTurn{Narrative: aiRawText}
		}
	} else {
		turn = GameTurn{Narrative: aiRawText}
	}

	// --- 6. SMART DICE & COMBAT ENGINE ---
	var plainTextEnemyLog string
	var logHTML string

	if turn.DiceRoll != nil {

		if turn.DiceRoll.RolledValue < 1 {
			turn.DiceRoll.RolledValue = rand.Intn(20) + 1
		}

		isPlayer := strings.ToLower(turn.DiceRoll.Source) == "player" || turn.DiceRoll.Source == ""

		if isPlayer {
			profBonus := getProficiencyBonus(charSheet.Level)
			isPro := isProficient(turn.DiceRoll.Skill, charSheet.Proficiencies)
			if turn.DiceRoll.Skill == "Attack" {
				isPro = true
			}

			if isPro {
				turn.DiceRoll.Modifier += profBonus
				turn.Narrative += fmt.Sprintf("\n(Proficiency +%d Applied)", profBonus)
			}

			total := turn.DiceRoll.RolledValue + turn.DiceRoll.Modifier
			turn.DiceRoll.Success = (total >= turn.DiceRoll.DC)

			if turn.DiceRoll.AmmoItem != "" {
				ammoName := fmt.Sprintf("1 %s", turn.DiceRoll.AmmoItem)
				charSheet.Inventory = updateInventory(charSheet.Inventory, ammoName, false)
				turn.Narrative += fmt.Sprintf("\n(Used %s)", ammoName)
			}

			if turn.DiceRoll.Success && turn.DiceRoll.DamageDie != "" {
				var dCount, dSize int
				_, err := fmt.Sscanf(turn.DiceRoll.DamageDie, "%dd%d", &dCount, &dSize)

				if err == nil && dSize > 0 {
					damageTotal := 0
					damageRolls := []int{}
					for i := 0; i < dCount; i++ {
						r := rand.Intn(dSize) + 1
						damageTotal += r
						damageRolls = append(damageRolls, r)
					}
					dmgMod := turn.DiceRoll.Modifier - profBonus
					if dmgMod < 0 {
						dmgMod = 0
					}

					finalDamage := damageTotal + dmgMod
					turn.Narrative += fmt.Sprintf("\n[SYSTEM] ⚔️ HIT! Damage Roll: %s(%v) + %d = **%d** %s damage!",
						turn.DiceRoll.DamageDie, damageRolls, dmgMod, finalDamage, turn.DiceRoll.DamageType)
				}
			}

		} else {
			// === ENEMY ROLL ===
			total := turn.DiceRoll.RolledValue + turn.DiceRoll.Modifier
			turn.DiceRoll.Success = (total >= turn.DiceRoll.DC)

			outcomeColor := "#F44336" // Red
			outcomeText := "FAILURE"
			if turn.DiceRoll.Success {
				outcomeColor = "#4CAF50" // Green
				outcomeText = "SUCCESS"
			}

			logHTML = fmt.Sprintf(
				`<div style="font-family:monospace; background-color:#2a2b2d; border-left:4px solid %s; padding:10px; margin:10px 0; border-radius:4px;">
					<div style="font-weight:bold; color:#E3E3E3; margin-bottom:4px;">%s (%s)</div>
					<div style="font-size:14px; color:#E3E3E3;">
						🎲 Roll: <span style="color:#fff">%d</span> + %d = <b>%d</b> 
						<span style="color:#888">vs DC %d</span>
					</div>
					<div style="font-weight:bold; color:%s; margin-top:4px;">%s</div>
				</div>`,
				outcomeColor, turn.DiceRoll.Source, turn.DiceRoll.Skill,
				turn.DiceRoll.RolledValue, turn.DiceRoll.Modifier, total,
				turn.DiceRoll.DC,
				outcomeColor, outcomeText)

			if turn.DiceRoll.Consequence != "" {
				logHTML += fmt.Sprintf("<div>%s</div>", turn.DiceRoll.Consequence)
			}
			turn.Narrative += logHTML

			plainTextEnemyLog = fmt.Sprintf("\n[SYSTEM] 🎲 ENEMY ROLL - %s (%s): Roll %d + %d = %d vs DC %d. Result: %s.",
				turn.DiceRoll.Source, turn.DiceRoll.Skill, turn.DiceRoll.RolledValue, turn.DiceRoll.Modifier, total, turn.DiceRoll.DC, outcomeText)

			if turn.DiceRoll.Consequence != "" {
				plainTextEnemyLog += " " + turn.DiceRoll.Consequence
			}
			turn.DiceRoll = nil
		}
	}
	// ------------------------------------

	// --- RESTING LOGIC ---
	if turn.LongRest {
		// 1. Restore HP to Max
		charSheet.HP = charSheet.MaxHP

		// 2. Clear Spell Slots (The critical part!)
		charSheet.SlotsUsed = make(map[string]int)

		turn.Narrative += "\n[SYSTEM] 💤 **LONG REST:** HP fully restored. Spell Slots regained."
	}

	if turn.ShortRest {
		// Simple Short Rest: Heal 1 Hit Die + Con Mod (Example logic)
		hitDie := getHitDie(charSheet.Class)
		conMod := getModifier(charSheet.Attributes["Con"])
		heal := rand.Intn(hitDie) + 1 + conMod
		if heal < 1 {
			heal = 1
		}

		// Don't overheat
		if charSheet.HP < charSheet.MaxHP {
			charSheet.HP += heal
			if charSheet.HP > charSheet.MaxHP {
				charSheet.HP = charSheet.MaxHP
			}
			turn.Narrative += fmt.Sprintf("\n[SYSTEM] ☕ **SHORT REST:** You spend a Hit Die and recover %d HP.", heal)
		} else {
			turn.Narrative += "\n[SYSTEM] ☕ **SHORT REST:** You catch your breath, but you are already at full health."
		}
		// Short rests usually reset Warlock slots, but we'll keep it simple for now
		if strings.EqualFold(charSheet.Class, "Warlock") {
			charSheet.SlotsUsed = make(map[string]int)
			turn.Narrative += " (Pact Magic restored)."
		}
	}
	// ---------------------

	fullTurnLog := turn.Narrative

	if plainTextEnemyLog != "" && logHTML != "" {
		fullTurnLog = strings.Replace(fullTurnLog, logHTML, plainTextEnemyLog, 1)
	}

	if turn.DiceRoll != nil {
		outcome := "Failure"
		if turn.DiceRoll.Success {
			outcome = "Success"
		}
		fullTurnLog += fmt.Sprintf("\n[SYSTEM] 🎲 %s Check (DC %d). Roll: %d. Result: %s.",
			turn.DiceRoll.Skill, turn.DiceRoll.DC, turn.DiceRoll.RolledValue, outcome)
		fullTurnLog += " " + turn.DiceRoll.Consequence
	}

	// --- NEW: SPELL SLOT CONSUMPTION LOGIC ---
	if turn.SpellLevelUsed > 0 {
		// Construct the key (Simple "Level X" or Warlock "Level X (Pact)")
		slotKey := fmt.Sprintf("Level %d", turn.SpellLevelUsed)

		if strings.EqualFold(charSheet.Class, "Warlock") {
			// Warlocks need to find the specific "Pact" key from their Limits
			// because they only have one type of slot
			pactLimits := calculateSpellLimits(&charSheet)
			for k := range pactLimits.Slots {
				if strings.Contains(k, "Pact") {
					slotKey = k
					break
				}
			}
		}

		if charSheet.SlotsUsed == nil {
			charSheet.SlotsUsed = make(map[string]int)
		}
		charSheet.SlotsUsed[slotKey]++
		fullTurnLog += fmt.Sprintf("\n[SYSTEM] 📉 Spell Slot Consumed: %s", slotKey)
	}
	// -----------------------------------------

	changes := []string{}
	if turn.GPChange != 0 {
		changes = append(changes, fmt.Sprintf("%+d GP", turn.GPChange))
	}
	if turn.SPChange != 0 {
		changes = append(changes, fmt.Sprintf("%+d SP", turn.SPChange))
	}
	if turn.XPChange != 0 {
		changes = append(changes, fmt.Sprintf("%+d XP", turn.XPChange))
	}

	if turn.AddedWeapon != nil && turn.AddedWeapon.Name != "" {
		charSheet.Weapons = append(charSheet.Weapons, *turn.AddedWeapon)
		fullTurnLog += fmt.Sprintf("\n[SYSTEM] ⚔️ Acquired Weapon: %s (%s %s)", turn.AddedWeapon.Name, turn.AddedWeapon.Damage, turn.AddedWeapon.DamageType)
	}
	if turn.AddedArmor != nil && turn.AddedArmor.Name != "" {
		charSheet.Armors = append(charSheet.Armors, *turn.AddedArmor)
		fullTurnLog += fmt.Sprintf("\n[SYSTEM] 🛡️ Acquired Armor: %s (Base AC: %d)", turn.AddedArmor.Name, turn.AddedArmor.BaseAC)
	}
	if turn.ItemAdded != "" {
		charSheet.Inventory = updateInventory(charSheet.Inventory, turn.ItemAdded, true)
	}
	if turn.ItemRemoved != "" {
		charSheet.Inventory = updateInventory(charSheet.Inventory, turn.ItemRemoved, false)
	}

	if len(changes) > 0 {
		fullTurnLog += fmt.Sprintf("\n[SYSTEM] 📝 Updates: %s", strings.Join(changes, ", "))
	}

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

			if isASILevel(charSheet.Class, charSheet.Level) {
				charSheet.AttributePoints += 2
				fullTurnLog += fmt.Sprintf("\n[SYSTEM] 💪 Ability Score Improvement! You gained 2 stat points (Total: %d). Check your Character Sheet.", charSheet.AttributePoints)
			}

			if charSheet.Level < len(xpTable) {
				charSheet.MaxXP = xpTable[charSheet.Level]
			}

			hitDie := getHitDie(charSheet.Class)
			conScore := charSheet.Attributes["Con"]
			conMod := getModifier(conScore)
			roll := rand.Intn(hitDie) + 1
			hpGain := roll + conMod
			if hpGain < 1 {
				hpGain = 1
			}

			charSheet.MaxHP += hpGain
			charSheet.HP += hpGain

			levelUpMsg := fmt.Sprintf("\n[SYSTEM] 🎉 LEVEL UP! You are now Level %d. HP Roll: 1d%d (%d) + %d (Con) = +%d Max HP.",
				charSheet.Level, hitDie, roll, conMod, hpGain)
			fullTurnLog += levelUpMsg
		}
	}

	if turn.SpellLearned != "" {
		charSheet.Spells = append(charSheet.Spells, turn.SpellLearned)
	}
	if turn.NewLoreItem != "" {
		appendToFile(LoreFile, "- "+turn.NewLoreItem+"\n")
	}

	updateAC(&charSheet)

	saveCharacter(charSheet)

	// old method(full log)
	// newEntry := fmt.Sprintf("PLAYER: %s\nGM: %s\n", playerInput, fullTurnLog)
	// appendToFile(HistoryFile, newEntry)

	// new method(10turns+summarize)
	updateMemorySystem(playerInput, fullTurnLog)

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(ChatResponse{Turn: turn})
}

func callOllamaToSummarize(textToSummarize string) string {
	// --- NEW, DETAILED PROMPT ---
	prompt := fmt.Sprintf(`SYSTEM: You are a dedicated campaign scribe. Your job is to summarize the following D&D gameplay chunk into a dense, detailed set of bullet points.
    
CRITICAL INSTRUCTIONS:
1. Capture specific details: NPC names, exact locations, lore drops, and player choices.
2. Preserve the narrative flavor, emotional tones, and important dialogue beats.
3. Ignore dice rolls, HP numbers, and raw game mechanics.
4. Format the output as a clean bulleted list (using standard asterisks * or dashes -).
5. DO NOT forget to include npc's interaction and dialogue with the players, preserve the npc characteristic as much as possible.

TEXT TO SUMMARIZE:
%s`, textToSummarize)

	reqBody := OllamaRequest{
		Model:  ModelName,
		Prompt: prompt,
		Stream: false,
	}
	jsonData, _ := json.Marshal(reqBody)

	// Call Ollama
	resp, err := http.Post(OllamaURL, "application/json", bytes.NewBuffer(jsonData))
	if err != nil {
		return "" // Fail silently if Ollama is down
	}
	defer resp.Body.Close()

	body, _ := ioutil.ReadAll(resp.Body)
	var ollamaResp OllamaResponse
	json.Unmarshal(body, &ollamaResp)

	return strings.TrimSpace(ollamaResp.Response)
}

// --- NEW HANDLER ---
func handleToggleArmor(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	type ToggleReq struct {
		Index int `json:"index"`
	}
	var req ToggleReq
	json.NewDecoder(r.Body).Decode(&req)

	charSheet := loadCharacter()
	if req.Index >= 0 && req.Index < len(charSheet.Armors) {

		targetArmor := &charSheet.Armors[req.Index]
		isEquipping := !targetArmor.Equipped

		if isEquipping {
			isShield := strings.ToLower(targetArmor.Type) == "shield"
			for i := range charSheet.Armors {
				otherArmor := &charSheet.Armors[i]
				otherIsShield := strings.ToLower(otherArmor.Type) == "shield"
				if isShield && otherIsShield {
					otherArmor.Equipped = false
				}
				if !isShield && !otherIsShield {
					otherArmor.Equipped = false
				}
			}
			targetArmor.Equipped = true
		} else {
			targetArmor.Equipped = false
		}
		updateAC(&charSheet)
		saveCharacter(charSheet)
	}
	w.WriteHeader(http.StatusOK)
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

	// Hapus file lama
	os.Remove(CharFile)
	os.WriteFile(HistoryFile, []byte(""), 0644)
	os.WriteFile(LoreFile, []byte("### KNOWN LORE ###\n"), 0644)

	// --- TAMBAHKAN INI ---
	os.Remove("memory_recent.txt")  // Hapus ingatan jangka pendek
	os.Remove("memory_summary.txt") // Hapus ringkasan cerita
	// ---------------------

	fmt.Println("--- GAME RESET: All memory files wiped ---")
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

// --- GAME LOGIC HELPERS ---

func getHitDie(className string) int {
	switch strings.ToLower(className) {
	case "barbarian":
		return 12
	case "fighter", "paladin", "ranger":
		return 10
	case "bard", "cleric", "druid", "monk", "rogue", "warlock":
		return 8
	case "wizard", "sorcerer":
		return 6
	default:
		return 8
	}
}

func getModifier(score int) int {
	return (score - 10) / 2
}

func isASILevel(className string, level int) bool {
	switch strings.ToLower(className) {
	case "fighter":
		return level == 4 || level == 6 || level == 8 || level == 12 || level == 14 || level == 16 || level == 19
	case "rogue":
		return level == 4 || level == 8 || level == 10 || level == 12 || level == 16 || level == 19
	default:
		return level == 4 || level == 8 || level == 12 || level == 16 || level == 19
	}
}

func handleUpdateAttributes(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	type UpdateRequest struct {
		Attributes  map[string]int `json:"attributes"`
		PointsSpent int            `json:"points_spent"`
	}
	var req UpdateRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Invalid data", http.StatusBadRequest)
		return
	}
	charSheet := loadCharacter()
	charSheet.Attributes = req.Attributes
	charSheet.AttributePoints -= req.PointsSpent
	if charSheet.AttributePoints < 0 {
		charSheet.AttributePoints = 0
	}
	updateAC(&charSheet)
	saveCharacter(charSheet)
	w.WriteHeader(http.StatusOK)
}

// --- INVENTORY HELPERS ---

func parseItem(input string) (string, int) {
	input = strings.TrimSpace(input)
	var qty int
	var name string
	_, err := fmt.Sscanf(input, "%d %s", &qty, &name)
	if err == nil {
		parts := strings.SplitN(input, " ", 2)
		if len(parts) == 2 {
			return strings.ToLower(strings.TrimSpace(parts[1])), qty
		}
	}
	return strings.ToLower(input), 1
}

func updateInventory(inventory []string, itemStr string, isAdding bool) []string {
	targetName, targetQty := parseItem(itemStr)
	cleanTarget := strings.TrimSuffix(targetName, "s")
	found := false

	for i, invItem := range inventory {
		existingName, existingQty := parseItem(invItem)
		cleanExisting := strings.TrimSuffix(existingName, "s")

		if cleanExisting == cleanTarget {
			found = true
			newQty := existingQty
			if isAdding {
				newQty += targetQty
			} else {
				newQty -= targetQty
			}

			if newQty > 0 {
				if newQty > 1 || isStackable(existingName) {
					inventory[i] = fmt.Sprintf("%d %s", newQty, existingName)
				} else {
					inventory[i] = existingName
				}
			} else {
				inventory = append(inventory[:i], inventory[i+1:]...)
			}
			break
		}
	}
	if isAdding && !found {
		inventory = append(inventory, itemStr)
	}
	return inventory
}

func isStackable(name string) bool {
	stackables := []string{"gold", "silver", "copper", "bolts", "arrows", "rations", "torches", "potions"}
	for _, s := range stackables {
		if strings.Contains(name, s) {
			return true
		}
	}
	return false
}

func getProficiencyBonus(level int) int {
	if level >= 17 {
		return 6
	}
	if level >= 13 {
		return 5
	}
	if level >= 9 {
		return 4
	}
	if level >= 5 {
		return 3
	}
	return 2
}

func isProficient(skillName string, proficiencies []string) bool {
	skillName = strings.ToLower(skillName)
	for _, p := range proficiencies {
		if strings.ToLower(p) == skillName {
			return true
		}
	}
	return false
}

func updateAC(char *CharacterSheet) {
	dexMod := getModifier(char.Attributes["Dex"])
	baseAC := 10
	shieldBonus := 0
	hasArmor := false

	for _, a := range char.Armors {
		if !a.Equipped {
			continue
		}

		if strings.ToLower(a.Type) == "shield" {
			shieldBonus += a.BaseAC
		} else if !hasArmor {
			hasArmor = true
			switch strings.ToLower(a.Type) {
			case "light":
				baseAC = a.BaseAC + dexMod
			case "medium":
				mod := dexMod
				if mod > 2 {
					mod = 2
				}
				baseAC = a.BaseAC + mod
			case "heavy":
				baseAC = a.BaseAC
			default:
				baseAC = a.BaseAC + dexMod
			}
		}
	}

	if !hasArmor {
		baseAC = 10 + dexMod
	}

	char.AC = baseAC + shieldBonus
}

func loadSpellDatabase() []SpellDef {
	data, err := os.ReadFile(SpellsFile)
	if err != nil {
		return []SpellDef{}
	}
	var spells []SpellDef
	json.Unmarshal(data, &spells)
	return spells
}

func calculateSpellLimits(char *CharacterSheet) SpellLimits {
	limits := SpellLimits{Slots: make(map[string]int)}
	className := strings.ToLower(char.Class)
	lvl := char.Level

	// --- WIZARD & CLERIC (Standard Spellcasting) ---
	if className == "wizard" || className == "cleric" {
		limits.MaxCantrips = 3
		if lvl >= 4 {
			limits.MaxCantrips = 4
		}
		if lvl >= 10 {
			limits.MaxCantrips = 5
		}

		mod := 0
		if className == "wizard" {
			mod = getModifier(char.Attributes["Int"])
		} else {
			mod = getModifier(char.Attributes["Wis"])
		}
		if mod < 1 {
			mod = 1
		}
		limits.MaxSpells = lvl + mod

		if lvl >= 1 {
			limits.Slots["Level 1"] = 2
		}
		if lvl >= 2 {
			limits.Slots["Level 1"] = 3
		}
		if lvl >= 3 {
			limits.Slots["Level 1"] = 4
			limits.Slots["Level 2"] = 2
		}
		if lvl >= 4 {
			limits.Slots["Level 2"] = 3
		}
		if lvl >= 5 {
			limits.Slots["Level 3"] = 2
		}
	}

	// --- WARLOCK (Pact Magic) ---
	if className == "warlock" {
		limits.MaxCantrips = 2
		if lvl >= 4 {
			limits.MaxCantrips = 3
		}
		if lvl >= 10 {
			limits.MaxCantrips = 4
		}

		knownCount := 2
		if lvl >= 2 {
			knownCount = 3
		}
		if lvl >= 3 {
			knownCount = 4
		}
		if lvl >= 4 {
			knownCount = 5
		}
		if lvl >= 5 {
			knownCount = 6
		}
		if lvl >= 6 {
			knownCount = 7
		}
		if lvl >= 7 {
			knownCount = 8
		}
		if lvl >= 8 {
			knownCount = 9
		}
		if lvl >= 9 {
			knownCount = 10
		}
		limits.MaxSpells = knownCount

		slotCount := 1
		slotLevel := 1

		if lvl >= 2 {
			slotCount = 2
		}
		if lvl >= 11 {
			slotCount = 3
		}
		if lvl >= 17 {
			slotCount = 4
		}

		if lvl >= 3 {
			slotLevel = 2
		}
		if lvl >= 5 {
			slotLevel = 3
		}
		if lvl >= 7 {
			slotLevel = 4
		}
		if lvl >= 9 {
			slotLevel = 5
		}

		slotKey := fmt.Sprintf("Level %d (Pact)", slotLevel)
		limits.Slots[slotKey] = slotCount
	}

	return limits
}

func updateMemorySystem(newPlayerInput string, newAiResponse string) {
	// 1. Always save to the "Human Backlog" (The raw file you already have)
	fullEntry := fmt.Sprintf("PLAYER: %s\nGM: %s\n", newPlayerInput, newAiResponse)
	appendToFile(HistoryFile, fullEntry)

	// 2. Append to the "Active/Recent" file (The AI's Short Term Memory)
	appendToFile(RecentLogFile, fullEntry)

	// 3. CHECK: Is the Recent file too big?
	recentBytes, _ := os.ReadFile(RecentLogFile)
	recentText := string(recentBytes)

	// Split by "PLAYER:" to count turns (roughly)
	turns := strings.Split(recentText, "PLAYER:")

	// If we have more than MaxRecentTurns (plus 1 for empty start split)
	if len(turns) > MaxRecentTurns+1 {
		// --- THE FLUSH LOGIC ---

		// 1. Identify the oldest turns (e.g., the first 5 turns)
		// We skip index 0 because it's usually empty string from Split
		turnsToSummarize := strings.Join(turns[1:6], "PLAYER:")
		turnsToKeep := "PLAYER:" + strings.Join(turns[6:], "PLAYER:") // Keep the rest

		// 2. Ask AI to summarize the old stuff
		summary := callOllamaToSummarize("PLAYER:" + turnsToSummarize)

		// 3. Add that summary to the Summary File
		appendToFile(SummaryFile, summary+"\n\n")

		// 4. Overwrite the Recent File with ONLY the remaining turns
		os.WriteFile(RecentLogFile, []byte(turnsToKeep), 0644)

		fmt.Println("--- [SYSTEM] Memory Optimized: Old turns summarized ---")
	}
}
