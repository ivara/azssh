package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/charmbracelet/bubbles/list"
	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/spf13/cobra"
)

// Cache TTL - how long before cache is considered expired
const cacheTTL = 30 * 24 * time.Hour // 30 days

// AppService represents an Azure App Service
type AppService struct {
	Name          string `json:"name"`
	ResourceGroup string `json:"resourceGroup"`
}

// Implement list.Item interface
func (a AppService) Title() string       { return a.Name }
func (a AppService) Description() string { return a.ResourceGroup }
func (a AppService) FilterValue() string { return a.Name + " " + a.ResourceGroup }

// Cache represents the cached app services data
type Cache struct {
	FetchedAt    time.Time    `json:"fetchedAt"`
	Subscription string       `json:"subscription"`
	Apps         []AppService `json:"apps"`
}

// Application states
type state int

const (
	stateLoading state = iota
	statePicking
	stateSSH
)

// Messages
type appsLoadedMsg struct {
	apps      []AppService
	fromCache bool
	cacheAge  time.Duration
	err       error
}

type sshFinishedMsg struct {
	err error
}

// Model is the main bubbletea model
type model struct {
	state        state
	list         list.Model
	spinner      spinner.Model
	apps         []AppService
	subscription string
	width        int
	height       int
	statusMsg    string
	err          error
}

// Styles
var (
	titleStyle = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("39"))

	statusStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("241"))

	errorStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("196"))
)

func initialModel() model {
	s := spinner.New()
	s.Spinner = spinner.Dot
	s.Style = lipgloss.NewStyle().Foreground(lipgloss.Color("39"))

	return model{
		state:   stateLoading,
		spinner: s,
	}
}

func (m model) Init() tea.Cmd {
	return tea.Batch(
		m.spinner.Tick,
		loadApps,
	)
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		switch msg.String() {
		case "ctrl+c":
			return m, tea.Quit
		case "esc":
			if m.state == statePicking {
				return m, tea.Quit
			}
		}

	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		if m.state == statePicking {
			m.list.SetSize(msg.Width, msg.Height-2)
		}
		return m, nil

	case spinner.TickMsg:
		if m.state == stateLoading {
			var cmd tea.Cmd
			m.spinner, cmd = m.spinner.Update(msg)
			return m, cmd
		}

	case appsLoadedMsg:
		if msg.err != nil {
			m.err = msg.err
			return m, tea.Quit
		}

		m.apps = msg.apps
		if len(m.apps) == 0 {
			m.err = fmt.Errorf("no SSH-capable app services found in current subscription")
			return m, tea.Quit
		}

		// Build status message
		if msg.fromCache {
			m.statusMsg = fmt.Sprintf("Cached data from %s ago (refreshing in background)", formatDuration(msg.cacheAge))
		}

		// Create list
		m.list = createList(m.apps, m.width, m.height)
		m.state = statePicking
		return m, nil

	case sshFinishedMsg:
		// SSH session ended, return to picker
		m.state = statePicking
		// Recreate list to ensure proper rendering after returning from SSH
		m.list = createList(m.apps, m.width, m.height)
		return m, nil
	}

	// Handle list updates when in picking state
	if m.state == statePicking {
		switch msg := msg.(type) {
		case tea.KeyMsg:
			if msg.String() == "enter" {
				selected := m.list.SelectedItem()
				if selected != nil {
					app := selected.(AppService)
					m.state = stateSSH
					return m, sshCmd(app)
				}
			}
		}

		var cmd tea.Cmd
		m.list, cmd = m.list.Update(msg)
		return m, cmd
	}

	return m, nil
}

func (m model) View() string {
	switch m.state {
	case stateLoading:
		return fmt.Sprintf("\n  %s Fetching app services...\n", m.spinner.View())

	case statePicking:
		var view string
		if m.statusMsg != "" {
			view = statusStyle.Render("  "+m.statusMsg) + "\n"
		}
		view += m.list.View()
		return view

	case stateSSH:
		return "" // SSH takes over the terminal
	}

	return ""
}

// createList creates a new list model with the given apps
func createList(apps []AppService, width, height int) list.Model {
	items := make([]list.Item, len(apps))
	for i, app := range apps {
		items[i] = app
	}

	delegate := list.NewDefaultDelegate()
	delegate.Styles.SelectedTitle = delegate.Styles.SelectedTitle.Foreground(lipgloss.Color("39"))
	delegate.Styles.SelectedDesc = delegate.Styles.SelectedDesc.Foreground(lipgloss.Color("241"))

	l := list.New(items, delegate, width, height-2)
	l.Title = "Azure App Services"
	l.Styles.Title = titleStyle
	l.SetShowStatusBar(true)
	l.SetFilteringEnabled(true)
	l.SetShowHelp(true)

	return l
}

// loadApps is a command that loads app services (from cache or Azure)
func loadApps() tea.Msg {
	// Check az dependency
	if _, err := exec.LookPath("az"); err != nil {
		return appsLoadedMsg{err: fmt.Errorf("az CLI not found. Install from https://aka.ms/installazurecli")}
	}

	// Get current subscription
	subscription, err := getCurrentSubscription()
	if err != nil {
		return appsLoadedMsg{err: fmt.Errorf("not logged in to Azure: %w", err)}
	}

	// Try to load cache
	cache, cacheErr := loadCache()

	if cacheErr == nil && isCacheValid(cache, subscription) {
		// Cache hit - use immediately
		age := time.Since(cache.FetchedAt)

		// Refresh in background
		go func() {
			if freshApps, err := fetchAppServices(); err == nil && len(freshApps) > 0 {
				_ = saveCache(freshApps, subscription)
			}
		}()

		return appsLoadedMsg{
			apps:      cache.Apps,
			fromCache: true,
			cacheAge:  age,
		}
	}

	// Cache miss - fetch from Azure
	apps, err := fetchAppServices()
	if err != nil {
		return appsLoadedMsg{err: err}
	}

	// Save to cache
	_ = saveCache(apps, subscription)

	return appsLoadedMsg{apps: apps}
}

// sshCmd returns a command that executes SSH into the app
func sshCmd(app AppService) tea.Cmd {
	return tea.Exec(sshExecCommand{app: app}, func(err error) tea.Msg {
		return sshFinishedMsg{err: err}
	})
}

// sshExecCommand implements tea.ExecCommand to print banner then run SSH
type sshExecCommand struct {
	app AppService
}

func (s sshExecCommand) Run() error {
	// Print connection banner
	fmt.Println()
	fmt.Println(lipgloss.NewStyle().
		Bold(true).
		Foreground(lipgloss.Color("39")).
		Render("━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━"))
	fmt.Printf("  Connecting to: %s\n", lipgloss.NewStyle().Bold(true).Render(s.app.Name))
	fmt.Printf("  Resource Group: %s\n", s.app.ResourceGroup)
	fmt.Println(lipgloss.NewStyle().
		Foreground(lipgloss.Color("241")).
		Render("  Type 'exit' or press Ctrl+D to return to picker"))
	fmt.Println(lipgloss.NewStyle().
		Bold(true).
		Foreground(lipgloss.Color("39")).
		Render("━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━"))
	fmt.Println()

	// Run SSH
	cmd := exec.Command("az", "webapp", "ssh", "--name", s.app.Name, "--resource-group", s.app.ResourceGroup)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func (s sshExecCommand) SetStdin(r io.Reader)  {}
func (s sshExecCommand) SetStdout(w io.Writer) {}
func (s sshExecCommand) SetStderr(w io.Writer) {}

// Helper functions (unchanged from before)

func getCurrentSubscription() (string, error) {
	cmd := exec.Command("az", "account", "show", "--query", "id", "-o", "tsv")
	output, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return string(output[:len(output)-1]), nil // trim newline
}

func getCacheDir() (string, error) {
	homeDir, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}

	cacheDir := filepath.Join(homeDir, ".cache", "azssh")
	if err := os.MkdirAll(cacheDir, 0755); err != nil {
		return "", err
	}

	return cacheDir, nil
}

func getCachePath() (string, error) {
	cacheDir, err := getCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(cacheDir, "apps.json"), nil
}

func loadCache() (*Cache, error) {
	cachePath, err := getCachePath()
	if err != nil {
		return nil, err
	}

	data, err := os.ReadFile(cachePath)
	if err != nil {
		return nil, err
	}

	var cache Cache
	if err := json.Unmarshal(data, &cache); err != nil {
		return nil, err
	}

	return &cache, nil
}

func saveCache(apps []AppService, subscription string) error {
	cachePath, err := getCachePath()
	if err != nil {
		return err
	}

	cache := Cache{
		FetchedAt:    time.Now(),
		Subscription: subscription,
		Apps:         apps,
	}

	data, err := json.MarshalIndent(cache, "", "  ")
	if err != nil {
		return err
	}

	// Write to temp file first, then rename (atomic write)
	tempPath := cachePath + ".tmp"
	if err := os.WriteFile(tempPath, data, 0644); err != nil {
		return err
	}

	return os.Rename(tempPath, cachePath)
}

func isCacheValid(cache *Cache, currentSubscription string) bool {
	if cache == nil {
		return false
	}

	// Check subscription matches
	if cache.Subscription != currentSubscription {
		return false
	}

	// Check cache age
	if time.Since(cache.FetchedAt) > cacheTTL {
		return false
	}

	// Check cache has data
	if len(cache.Apps) == 0 {
		return false
	}

	return true
}

func fetchAppServices() ([]AppService, error) {
	cmd := exec.Command("az", "webapp", "list",
		"--query", "[?kind=='app,linux' || contains(kind, 'linux')].{name:name, resourceGroup:resourceGroup}",
		"-o", "json")

	output, err := cmd.Output()
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			return nil, fmt.Errorf("az webapp list failed: %s", string(exitErr.Stderr))
		}
		return nil, fmt.Errorf("az webapp list failed: %w", err)
	}

	var apps []AppService
	if err := json.Unmarshal(output, &apps); err != nil {
		return nil, fmt.Errorf("failed to parse az output: %w", err)
	}

	return apps, nil
}

func formatDuration(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%d seconds", int(d.Seconds()))
	}
	if d < time.Hour {
		return fmt.Sprintf("%d minutes", int(d.Minutes()))
	}
	if d < 24*time.Hour {
		hours := int(d.Hours())
		if hours == 1 {
			return "1 hour"
		}
		return fmt.Sprintf("%d hours", hours)
	}
	days := int(d.Hours() / 24)
	if days == 1 {
		return "1 day"
	}
	return fmt.Sprintf("%d days", days)
}

var rootCmd = &cobra.Command{
	Use:   "azssh",
	Short: "SSH into Azure App Services",
	Long:  `A TUI tool to select and SSH into Azure Linux App Services.`,
	Run: func(cmd *cobra.Command, args []string) {
		p := tea.NewProgram(
			initialModel(),
			tea.WithAltScreen(),
		)

		if m, err := p.Run(); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		} else if m, ok := m.(model); ok && m.err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", m.err)
			os.Exit(1)
		}
	},
}

func Execute() {
	cobra.CheckErr(rootCmd.Execute())
}
