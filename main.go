package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/widget"

	"github.com/LarsEckart/huey/config"
	"github.com/LarsEckart/huey/hue"
)

func main() {
	instance, primary, instanceErr := acquireSingleInstance()
	if instanceErr == nil {
		defer instance.Close()
		if !primary {
			if instanceErr = instance.Activate(); instanceErr == nil {
				return
			}
		}
	}

	a := app.New()
	a.SetIcon(appIcon)
	w := a.NewWindow("Huey")
	w.Resize(fyne.NewSize(300, 400))

	if instanceErr != nil {
		w.SetContent(widget.NewLabel(fmt.Sprintf("Failed to activate Huey: %v", instanceErr)))
		w.ShowAndRun()
		return
	}
	instance.Listen(func() {
		fyne.Do(func() {
			w.Show()
			restoreWindow()
			w.RequestFocus()
		})
	})

	cfg, err := config.Load()
	if err != nil {
		w.SetContent(widget.NewLabel(fmt.Sprintf("Failed to load config: %v", err)))
		w.ShowAndRun()
		return
	}

	if !cfg.IsConfigured() {
		showSetup(w, a, cfg)
		return
	}

	client := hue.NewClient(cfg.BridgeIP, cfg.Username)
	showTabs(w, client)
	w.ShowAndRun()
}

func showSetup(w fyne.Window, a fyne.App, cfg *config.Config) {
	bridgeEntry := widget.NewEntry()
	bridgeEntry.SetPlaceHolder("192.168.1.x")

	status := widget.NewLabel("Looking for Hue bridges...")
	bridgeOptions := make(map[string]string)
	bridgeSelect := widget.NewSelect(nil, func(selected string) {
		if ip := bridgeOptions[selected]; ip != "" {
			bridgeEntry.SetText(ip)
		}
	})
	bridgeSelect.PlaceHolder = "Choose a detected bridge"
	bridgeSelect.Hide()

	pairLabel := "Pair"
	setupHint := "Press the button on your bridge, then click Pair."
	if cfg.Username != "" {
		pairLabel = "Use Saved Pairing"
		setupHint = "Choose or enter your bridge IP to use the saved pairing."
	}

	var pairBtn *widget.Button
	pairBtn = widget.NewButton(pairLabel, func() {
		ip := strings.TrimSpace(bridgeEntry.Text)
		if ip == "" {
			status.SetText("Enter the bridge IP address.")
			return
		}
		pairBtn.Disable()

		go func() {
			if cfg.Username != "" {
				if err := useSavedPairing(w, cfg, ip); err != nil {
					status.SetText(fmt.Sprintf("Failed to save config: %v", err))
					pairBtn.Enable()
				}
				return
			}

			status.SetText("Press the button on your Hue bridge, then wait...")
			client := hue.NewClient(ip, "")
			username, err := client.Register("huey-win#pc")
			if err != nil {
				status.SetText(fmt.Sprintf("Error: %v", err))
				pairBtn.Enable()
				return
			}
			cfg := &config.Config{BridgeIP: ip, Username: username}
			if err := cfg.Save(); err != nil {
				status.SetText(fmt.Sprintf("Failed to save config: %v", err))
				pairBtn.Enable()
				return
			}
			authedClient := hue.NewClient(ip, username)
			fyne.Do(func() { showTabs(w, authedClient) })
		}()
	})

	w.SetContent(container.NewVBox(
		widget.NewLabel("Hue Bridge Setup"),
		widget.NewLabel("Bridge IP:"),
		bridgeSelect,
		bridgeEntry,
		widget.NewLabel(""),
		widget.NewLabel(setupHint),
		pairBtn,
		status,
	))

	go discoverSetupBridges(w, cfg, bridgeEntry, bridgeSelect, bridgeOptions, status)
	w.ShowAndRun()
}

func useSavedPairing(w fyne.Window, cfg *config.Config, ip string) error {
	cfg.BridgeIP = ip
	if err := cfg.Save(); err != nil {
		return err
	}

	client := hue.NewClient(cfg.BridgeIP, cfg.Username)
	fyne.Do(func() { showTabs(w, client) })
	return nil
}

func discoverSetupBridges(
	w fyne.Window,
	cfg *config.Config,
	bridgeEntry *widget.Entry,
	bridgeSelect *widget.Select,
	bridgeOptions map[string]string,
	status *widget.Label,
) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	bridges, err := discoverBridges(ctx)
	if err != nil {
		status.SetText("Automatic discovery failed. Enter your bridge IP manually.")
		return
	}

	switch len(bridges) {
	case 0:
		status.SetText("No bridge found automatically. Enter your bridge IP manually.")
	case 1:
		bridgeEntry.SetText(bridges[0].InternalIPAddress)
		if cfg.Username != "" {
			if err := useSavedPairing(w, cfg, bridges[0].InternalIPAddress); err != nil {
				status.SetText(fmt.Sprintf("Failed to save config: %v", err))
			}
			return
		}
		status.SetText(fmt.Sprintf("Found bridge at %s. Press the bridge button, then click Pair.", bridges[0].InternalIPAddress))
	default:
		labels := make([]string, 0, len(bridges))
		for _, bridge := range bridges {
			label := bridge.DisplayName()
			bridgeOptions[label] = bridge.InternalIPAddress
			labels = append(labels, label)
		}
		bridgeSelect.Options = labels
		bridgeSelect.SetSelected(labels[0])
		bridgeSelect.Show()
		bridgeEntry.SetText(bridges[0].InternalIPAddress)
		if cfg.Username != "" {
			status.SetText("Choose your bridge, then click Use Saved Pairing.")
			return
		}
		status.SetText("Choose your bridge, press its button, then click Pair.")
	}
}

type discoveredBridge struct {
	ID                string `json:"id"`
	InternalIPAddress string `json:"internalipaddress"`
}

func (bridge discoveredBridge) DisplayName() string {
	if bridge.ID == "" {
		return bridge.InternalIPAddress
	}
	return fmt.Sprintf("%s (%s)", bridge.InternalIPAddress, bridge.ID)
}

func discoverBridges(ctx context.Context) ([]discoveredBridge, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://discovery.meethue.com/", nil)
	if err != nil {
		return nil, fmt.Errorf("create discovery request: %w", err)
	}

	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("get discovery service: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("discovery service returned %s", resp.Status)
	}

	var bridges []discoveredBridge
	if err := json.NewDecoder(resp.Body).Decode(&bridges); err != nil {
		return nil, fmt.Errorf("decode discovery response: %w", err)
	}

	return normalizeDiscoveredBridges(bridges), nil
}

func normalizeDiscoveredBridges(bridges []discoveredBridge) []discoveredBridge {
	unique := make(map[string]discoveredBridge, len(bridges))
	for _, bridge := range bridges {
		bridge.ID = strings.TrimSpace(bridge.ID)
		bridge.InternalIPAddress = strings.TrimSpace(bridge.InternalIPAddress)
		if bridge.InternalIPAddress == "" {
			continue
		}
		key := cmp.Or(bridge.ID, bridge.InternalIPAddress)
		unique[key] = bridge
	}

	normalized := make([]discoveredBridge, 0, len(unique))
	for _, bridge := range unique {
		normalized = append(normalized, bridge)
	}

	slices.SortFunc(normalized, func(a, b discoveredBridge) int {
		if idOrder := cmp.Compare(a.ID, b.ID); idOrder != 0 {
			return idOrder
		}
		return cmp.Compare(a.InternalIPAddress, b.InternalIPAddress)
	})

	return normalized
}

func showTabs(w fyne.Window, client *hue.Client) {
	rooms := newBridgeTab("rooms and zones", client.GetGroups, func(content *fyne.Container, groups []hue.Group) {
		showRooms(w, client, content, groups)
	})
	lights := newBridgeTab("lights", client.GetLights, func(content *fyne.Container, lights []hue.Light) {
		showLights(w, client, content, lights)
	})
	w.SetContent(container.NewAppTabs(
		container.NewTabItem("Rooms", rooms),
		container.NewTabItem("Lights", lights),
	))
}

func newBridgeTab[T any](resource string, fetch func() (T, error), show func(*fyne.Container, T)) *container.Scroll {
	content := container.NewVBox()
	scroll := container.NewVScroll(content)
	var load func()
	load = func() {
		progress := widget.NewProgressBarInfinite()
		content.RemoveAll()
		content.Add(widget.NewLabel("Loading " + resource + "…"))
		content.Add(progress)
		scroll.ScrollToTop()
		scroll.Refresh()

		go func() {
			items, err := fetch()
			fyne.Do(func() {
				defer scroll.Refresh()
				progress.Stop()
				content.RemoveAll()
				if err != nil {
					message := widget.NewLabel("Couldn't load " + resource + " from your Hue Bridge.\n\n" +
						"Check that the bridge has power, your PC is on the same local network, " +
						"and the saved bridge IP is correct. Then try again.")
					message.Wrapping = fyne.TextWrapWord
					content.Add(message)
					content.Add(widget.NewButton("Retry", load))
					details := fmt.Sprintf("Loading %s: %s", resource, bridgeDebugDetails(err))
					content.Add(widget.NewButton("Copy debug details", func() {
						fyne.CurrentApp().Clipboard().SetContent(details)
					}))
					return
				}

				show(content, items)
				content.Add(layout.NewSpacer())
				content.Add(widget.NewButton("Refresh", load))
			})
		}()
	}

	load()
	return scroll
}

func bridgeDebugDetails(err error) string {
	details := err.Error()
	var requestErr *url.Error
	if !errors.As(err, &requestErr) || requestErr.URL == "" {
		return details
	}

	// The Hue API puts the pairing credential in the URL path. Keep only the origin.
	origin := "[bridge URL omitted]"
	if u, err := url.Parse(requestErr.URL); err == nil && u.Host != "" {
		origin = u.Scheme + "://" + u.Host
	}
	details = strings.ReplaceAll(details, strconv.Quote(requestErr.URL), strconv.Quote(origin))
	return strings.ReplaceAll(details, requestErr.URL, origin)
}

func showRooms(w fyne.Window, client *hue.Client, content *fyne.Container, groups []hue.Group) {
	var filtered []hue.Group
	for _, g := range groups {
		if g.Type == "Room" || g.Type == "Zone" {
			filtered = append(filtered, g)
		}
	}

	if len(filtered) == 0 {
		content.Add(widget.NewLabel("No rooms or zones found."))
		return
	}

	var mu sync.Mutex

	for _, g := range filtered {
		label := widget.NewLabel(fmt.Sprintf("%s  (%s)", g.Name, g.Type))

		toggle := widget.NewCheck("", func(on bool) {
			mu.Lock()
			defer mu.Unlock()
			if err := client.SetGroupState(g.ID, hue.GroupAction{On: &on}); err != nil {
				dialog.ShowError(fmt.Errorf("failed to set %s: %w", g.Name, err), w)
			}
		})
		toggle.Checked = g.AnyOn

		rowContent := container.NewHBox(toggle, label, layout.NewSpacer())
		tappableRow := newTappableRow(rowContent, func() {
			toggle.SetChecked(!toggle.Checked)
		})
		content.Add(tappableRow)
	}
}

func showLights(w fyne.Window, client *hue.Client, content *fyne.Container, lights []hue.Light) {
	if len(lights) == 0 {
		content.Add(widget.NewLabel("No lights found."))
		return
	}

	var mu sync.Mutex

	for _, l := range lights {
		label := widget.NewLabel(fmt.Sprintf("%s  (%s)", l.Name, l.Type))

		toggle := widget.NewCheck("", func(on bool) {
			mu.Lock()
			defer mu.Unlock()
			if err := client.SetLightState(l.ID, hue.LightState{On: &on}); err != nil {
				dialog.ShowError(fmt.Errorf("failed to set %s: %w", l.Name, err), w)
			}
		})
		toggle.Checked = l.On

		bri := l.Brightness
		slider := widget.NewSlider(0, 254)
		slider.Value = float64(bri)
		slider.OnChanged = func(val float64) {
			mu.Lock()
			defer mu.Unlock()
			b := int(val)
			go func() {
				if err := client.SetLightState(l.ID, hue.LightState{Brightness: &b}); err != nil {
					dialog.ShowError(fmt.Errorf("failed to set brightness for %s: %w", l.Name, err), w)
				}
			}()
		}

		tappableRow := newTappableRow(container.NewHBox(toggle, label, layout.NewSpacer()), func() {
			toggle.SetChecked(!toggle.Checked)
		})
		content.Add(container.NewVBox(tappableRow, slider))
	}
}

// tappableRow wraps any content and makes the entire area tappable.
type tappableRow struct {
	widget.BaseWidget
	content fyne.CanvasObject
	onTap   func()
}

func newTappableRow(content fyne.CanvasObject, onTap func()) *tappableRow {
	t := &tappableRow{content: content, onTap: onTap}
	t.ExtendBaseWidget(t)
	return t
}

func (t *tappableRow) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(t.content)
}

func (t *tappableRow) Tapped(_ *fyne.PointEvent) {
	if t.onTap != nil {
		t.onTap()
	}
}
