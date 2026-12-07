package controller

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"gorm.io/gorm"
)

const (
	openLuxAutoSalesDefaultIntervalMinutes = 30
	openLuxAutoSalesDefaultRatioUnit       = 2.0
	openLuxAutoSalesDefaultMultiplier      = 1.0
	openLuxAutoSalesDefaultGroupFactor     = 1.25
	openLuxAutoSalesNotifyType             = "openlux_auto_sales"
	openLuxAutoSalesStateCap               = 500
	openLuxAutoSalesResultNameCap          = 20
	openLuxAutoSalesResultNoticeCap        = 10
	openLuxAutoSalesNoticePreviewRunes     = 400
)

type openLuxAutoSalesHandler struct{}

func (openLuxAutoSalesHandler) Type() string { return model.SystemTaskTypeOpenLuxAutoSales }

func (openLuxAutoSalesHandler) Enabled() bool {
	return common.GetEnvOrDefaultBool("OPENLUX_AUTO_SALES_ENABLED", true)
}

func (openLuxAutoSalesHandler) Interval() time.Duration {
	minutes := common.GetEnvOrDefault("OPENLUX_AUTO_SALES_INTERVAL_MINUTES", openLuxAutoSalesDefaultIntervalMinutes)
	if minutes < 1 || minutes > 10080 {
		minutes = openLuxAutoSalesDefaultIntervalMinutes
	}
	return time.Duration(minutes) * time.Minute
}

func (openLuxAutoSalesHandler) NewPayload() any { return nil }

type openLuxAutoSalesConfig struct {
	RatioUnit   float64
	Multiplier  float64
	GroupFactor float64
}

func loadOpenLuxAutoSalesConfig() openLuxAutoSalesConfig {
	cfg := openLuxAutoSalesConfig{
		RatioUnit:   openLuxAutoSalesDefaultRatioUnit,
		Multiplier:  openLuxAutoSalesDefaultMultiplier,
		GroupFactor: openLuxAutoSalesDefaultGroupFactor,
	}
	if raw := strings.TrimSpace(os.Getenv("OPENLUX_AUTO_SALES_RATIO_UNIT")); raw != "" {
		if parsed, err := strconv.ParseFloat(raw, 64); err == nil && parsed > 0 && !math.IsNaN(parsed) && !math.IsInf(parsed, 0) {
			cfg.RatioUnit = parsed
		}
	}
	if raw := strings.TrimSpace(os.Getenv("OPENLUX_AUTO_SALES_MULTIPLIER")); raw != "" {
		if parsed, err := strconv.ParseFloat(raw, 64); err == nil && parsed >= 1 && parsed <= 1000 && !math.IsNaN(parsed) && !math.IsInf(parsed, 0) {
			cfg.Multiplier = parsed
		}
	}
	if raw := strings.TrimSpace(os.Getenv("OPENLUX_AUTO_SALES_GROUP_FACTOR")); raw != "" {
		if parsed, err := strconv.ParseFloat(raw, 64); err == nil && parsed > 0 && !math.IsNaN(parsed) && !math.IsInf(parsed, 0) {
			cfg.GroupFactor = parsed
		}
	}
	return cfg
}

type openLuxAnnouncementItem struct {
	Content     string `json:"content"`
	PublishDate string `json:"publishDate"`
	Type        string `json:"type,omitempty"`
}

type openLuxAnnouncementsEnvelope struct {
	Success bool `json:"success"`
	Data    struct {
		Enabled bool                      `json:"enabled"`
		Items   []openLuxAnnouncementItem `json:"items"`
		Total   int                       `json:"total"`
	} `json:"data"`
}

type openLuxNoticeSummary struct {
	PublishDate string `json:"publish_date"`
	Type        string `json:"type,omitempty"`
	Content     string `json:"content"`
}

type openLuxMissingKeyGroup struct {
	Group            string   `json:"group"`
	SourceGroupRatio float64  `json:"source_group_ratio"`
	Models           []string `json:"models,omitempty"`
}

type openLuxAutoSalesState struct {
	BaselineInitialized      bool              `json:"baseline_initialized"`
	LastCheckedAt            int64             `json:"last_checked_at"`
	SeenAnnouncementIDs      []string          `json:"seen_announcement_ids,omitempty"`
	KnownUpstreamGroups      []string          `json:"known_upstream_groups,omitempty"`
	KnownModelPrices         map[string]string `json:"known_model_prices,omitempty"`
	NotifiedMissingKeyHashes map[string]string `json:"notified_missing_key_hashes,omitempty"`
	AutoDisabledGroups       []string          `json:"auto_disabled_groups,omitempty"`
	AutoHiddenModels         []string          `json:"auto_hidden_models,omitempty"`
}

type openLuxAutoSalesResult struct {
	Version              string                   `json:"version"`
	FetchedAt            int64                    `json:"fetched_at"`
	Baseline             bool                     `json:"baseline"`
	Changed              bool                     `json:"changed"`
	Multiplier           float64                  `json:"multiplier"`
	GroupFactor          float64                  `json:"group_factor"`
	PublishedGroupsCount int                      `json:"published_groups_count"`
	PublishedGroups      []string                 `json:"published_groups,omitempty"`
	AddedModelsCount     int                      `json:"added_models_count"`
	AddedModels          []string                 `json:"added_models,omitempty"`
	UpdatedModelsCount   int                      `json:"updated_models_count"`
	UpdatedModels        []string                 `json:"updated_models,omitempty"`
	RemovedModelsCount   int                      `json:"removed_models_count"`
	RemovedModels        []string                 `json:"removed_models,omitempty"`
	DisabledGroupsCount  int                      `json:"disabled_groups_count"`
	DisabledGroups       []string                 `json:"disabled_groups,omitempty"`
	HiddenModelsCount    int                      `json:"hidden_models_count"`
	HiddenModels         []string                 `json:"hidden_models,omitempty"`
	MissingKeyCount      int                      `json:"missing_key_count"`
	MissingKeyGroups     []openLuxMissingKeyGroup `json:"missing_key_groups,omitempty"`
	NewNoticesCount      int                      `json:"new_notices_count"`
	NewNotices           []openLuxNoticeSummary   `json:"new_notices,omitempty"`
}

func fetchOpenLuxAnnouncements(ctx context.Context, pageSize int) ([]openLuxAnnouncementItem, error) {
	token := strings.TrimSpace(os.Getenv("OPENLUX_ACCOUNT_TOKEN"))
	var envelope openLuxAnnouncementsEnvelope
	path := fmt.Sprintf("/api/announcements?page=1&page_size=%d", pageSize)
	if err := fetchOpenLuxJSON(ctx, path, token, &envelope); err != nil {
		return nil, err
	}
	if !envelope.Success || !envelope.Data.Enabled || len(envelope.Data.Items) == 0 {
		return nil, nil
	}
	items := make([]openLuxAnnouncementItem, 0, len(envelope.Data.Items))
	for _, item := range envelope.Data.Items {
		item.Content = strings.TrimSpace(item.Content)
		item.PublishDate = strings.TrimSpace(item.PublishDate)
		if item.Content == "" {
			continue
		}
		items = append(items, item)
	}
	return items, nil
}

func limitTaskResultNames(names []string, limit int) []string {
	if len(names) == 0 {
		return nil
	}
	out := make([]string, 0, min(len(names), limit))
	for _, name := range names {
		if len(out) >= limit {
			break
		}
		if len(name) <= 256 {
			out = append(out, name)
		}
	}
	return out
}

func truncateNoticePreview(s string, maxRunes int) string {
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes]) + "…"
}

func formatAnnouncementBeijingTime(raw string) string {
	if raw == "" {
		return ""
	}
	parsed, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		parsed, err = time.Parse(time.RFC3339, raw)
	}
	if err != nil {
		return raw
	}
	return parsed.In(time.FixedZone("CST", 8*3600)).Format("2006-01-02 15:04")
}

func (openLuxAutoSalesHandler) Run(ctx context.Context, task *model.SystemTask, runnerID string) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	cfg := loadOpenLuxAutoSalesConfig()
	var state openLuxAutoSalesState
	savedState, err := model.LoadOpenLuxAutoSalesState()
	if err == nil && savedState != "" {
		err = common.UnmarshalJsonStr(savedState, &state)
	}

	var (
		result          *openLuxAutoSalesResult
		encodedState    []byte
		alertMissing    []openLuxMissingKeyGroup
		fullNewNotices  []openLuxAnnouncementItem
		publishedGroups []string
		addedModels     []string
		updatedModels   []string
		removedModels   []string
		disabledGroups  []string
		hiddenModels    []string
	)

	if err == nil {
		pageSize := 20
		if !state.BaselineInitialized {
			pageSize = 50
		}
		var fetchedNotices []openLuxAnnouncementItem
		fetchedNotices, err = fetchOpenLuxAnnouncements(ctx, pageSize)
		if err == nil {
			var catalog *openLuxCatalog
			var version string
			catalog, _, version, err = fetchOpenLuxCatalog(ctx)
			if err == nil && len(catalog.ModelRatios) > 0 {
				err = common.NewMessage("Model-specific upstream group rates require verification before import")
			}
			if err == nil {
				now := time.Now().Unix()
				baseline := !state.BaselineInitialized

				// 1. Diff announcements (OpenLux returns newest first; iterate oldest-to-newest).
				seenSet := make(map[string]bool, len(state.SeenAnnouncementIDs))
				for _, id := range state.SeenAnnouncementIDs {
					seenSet[id] = true
				}
				for i := len(fetchedNotices) - 1; i >= 0; i-- {
					item := fetchedNotices[i]
					sum := sha256.Sum256([]byte(item.PublishDate + "\n" + item.Content))
					id := fmt.Sprintf("%x", sum)[:16]
					if seenSet[id] {
						continue
					}
					seenSet[id] = true
					state.SeenAnnouncementIDs = append(state.SeenAnnouncementIDs, id)
					if !baseline {
						fullNewNotices = append(fullNewNotices, item)
					}
				}
				if len(state.SeenAnnouncementIDs) > openLuxAutoSalesStateCap {
					state.SeenAnnouncementIDs = state.SeenAnnouncementIDs[len(state.SeenAnnouncementIDs)-openLuxAutoSalesStateCap:]
				}

				// 2. Index supported catalog models and normalized price expressions.
				catalogModelsByName := make(map[string]openLuxModel, len(catalog.Models))
				currentModelPrices := make(map[string]string, len(catalog.Models))
				groupSupportedCount := make(map[string]int, len(catalog.Groups))
				for _, candidate := range catalog.Models {
					catalogModelsByName[candidate.Name] = candidate
					if len(candidate.Name) <= 128 && !strings.ContainsAny(candidate.Name, ",\r\n") {
						if expr, exprErr := openLuxPriceExpression(candidate, cfg.RatioUnit, 1, 1); exprErr == nil {
							currentModelPrices[candidate.Name] = expr
							for _, g := range candidate.Groups {
								groupSupportedCount[g]++
							}
						} else {
							currentModelPrices[candidate.Name] = ""
						}
					}
				}

				// 3. Reconcile managed OpenLux groups (auto-publish & group offline disable).
				owned := billing_setting.GetOpenLuxSales()
				topups := map[string]float64{}
				if topupErr := common.UnmarshalJsonStr(common.TopupGroupRatio2JSONString(), &topups); topupErr != nil {
					err = topupErr
				}

				currentGroupRatios := ratio_setting.GetGroupRatioCopy()
				managedGroupNames := make([]string, 0, len(owned))
				for group := range owned {
					managedGroupNames = append(managedGroupNames, group)
				}
				slices.Sort(managedGroupNames)

				addedSet := map[string]bool{}
				updatedSet := map[string]bool{}
				removedSet := map[string]bool{}
				candidateHiddenSet := map[string]bool{}
				nextAutoDisabled := map[string]bool{}
				for _, g := range state.AutoDisabledGroups {
					nextAutoDisabled[g] = true
				}

				var groupsToPublish []model.OpenLuxSalePlanGroup
				if err == nil {
					for _, group := range managedGroupNames {
						sale := owned[group]
						ch, chErr := model.GetChannelById(sale.ChannelID, false)
						if chErr != nil {
							continue
						}
						if ch.Status == common.ChannelStatusManuallyDisabled && !nextAutoDisabled[group] {
							continue
						}
						_, inGroups := catalog.Groups[group]
						sourceRatio, hasRatio := catalog.Ratios[group]
						if !inGroups || !hasRatio {
							if ch.Status != common.ChannelStatusManuallyDisabled {
								for modelName := range sale.Models {
									removedSet[modelName] = true
									candidateHiddenSet[modelName] = true
								}
								if model.UpdateChannelStatus(sale.ChannelID, "", common.ChannelStatusManuallyDisabled, "OpenLux group offline") {
									disabledGroups = append(disabledGroups, group)
								}
							}
							nextAutoDisabled[group] = true
							continue
						}

						topupRatio := 1.0
						if savedTopup, exists := topups[group]; exists {
							topupRatio = savedTopup
						}
						targetGroupRatio := sourceRatio * cfg.GroupFactor
						var item model.OpenLuxSalePlanGroup
						item, err = buildOpenLuxSaleGroupPlan(catalog, version, group, cfg.RatioUnit, cfg.Multiplier, sourceRatio, targetGroupRatio, topupRatio)
						if err != nil {
							break
						}
						if len(item.Models) == 0 {
							if ch.Status != common.ChannelStatusManuallyDisabled {
								for modelName := range sale.Models {
									removedSet[modelName] = true
									candidateHiddenSet[modelName] = true
								}
								if model.UpdateChannelStatus(sale.ChannelID, "", common.ChannelStatusManuallyDisabled, "OpenLux group has no supported models") {
									disabledGroups = append(disabledGroups, group)
								}
							}
							nextAutoDisabled[group] = true
							continue
						}

						needsPublish := false
						expectedModels := make([]string, 0, len(item.Models))
						for modelName, newPrice := range item.Models {
							expectedModels = append(expectedModels, modelName)
							oldPrice, existed := sale.Models[modelName]
							if !existed {
								addedSet[modelName] = true
								needsPublish = true
							} else if oldPrice != newPrice {
								updatedSet[modelName] = true
								needsPublish = true
							}
						}
						slices.Sort(expectedModels)
						for modelName := range sale.Models {
							if _, stillPresent := item.Models[modelName]; !stillPresent {
								removedSet[modelName] = true
								candidateHiddenSet[modelName] = true
								needsPublish = true
							}
						}
						localRatio, hasLocalRatio := currentGroupRatios[group]
						if !sale.NormalizedPrices || sale.Multiplier != cfg.Multiplier || !hasLocalRatio || localRatio != item.GroupRatio {
							needsPublish = true
						}
						actualModels := make([]string, 0, len(ch.GetModels()))
						for _, rawModel := range ch.GetModels() {
							trimmed := strings.TrimSpace(rawModel)
							if trimmed != "" && !slices.Contains(actualModels, trimmed) {
								actualModels = append(actualModels, trimmed)
							}
						}
						slices.Sort(actualModels)
						if ch.Status != common.ChannelStatusEnabled || !slices.Equal(actualModels, expectedModels) {
							needsPublish = true
						}
						delete(nextAutoDisabled, group)
						if needsPublish {
							groupsToPublish = append(groupsToPublish, item)
						}
					}
				}

				// 4. Publish updated managed groups atomically.
				if err == nil && len(groupsToPublish) > 0 {
					var metadata map[string]model.MetadataValues
					var vendors map[string]model.Vendor
					_, metadata, vendors, err = openLuxMetadataFromCatalog(catalog, "zh")
					if err == nil {
						for range 2 {
							var localVersion string
							localVersion, err = model.PreviewOpenLuxSalesGroups(groupsToPublish)
							if err != nil {
								break
							}
							plan := model.OpenLuxSalesPlan{Groups: groupsToPublish, LocalVersion: localVersion}
							_, err = model.PublishOpenLuxSales(plan, map[string]string{}, metadata, vendors)
							if !errors.Is(err, model.ErrOpenLuxSalesConflict) {
								break
							}
						}
					}
					if err == nil {
						for _, g := range groupsToPublish {
							publishedGroups = append(publishedGroups, g.Group)
						}
					}
				}

				// 5. Remove upstream-retired models from any non-OpenLuxSales OpenLux channels,
				// and hide/unhide exact-match model metadata based on remaining enabled routes.
				if err == nil {
					if !baseline {
						for prevModel := range state.KnownModelPrices {
							if _, exists := catalogModelsByName[prevModel]; !exists {
								candidateHiddenSet[prevModel] = true
							}
						}
					}
					managedChannelIDs := make(map[int]bool, len(owned))
					for _, sale := range owned {
						if sale.ChannelID > 0 {
							managedChannelIDs[sale.ChannelID] = true
						}
					}
					extraRemoved, cleanErr := removeRetiredModelsFromUnmanagedOpenLuxChannels(catalogModelsByName, catalog.Groups, managedChannelIDs)
					if cleanErr != nil {
						err = cleanErr
					} else {
						for _, m := range extraRemoved {
							removedSet[m] = true
							candidateHiddenSet[m] = true
						}
					}
				}

				if err == nil && (len(disabledGroups) > 0 || len(candidateHiddenSet) > 0 || len(state.AutoHiddenModels) > 0) {
					if len(disabledGroups) > 0 {
						model.InitChannelCache()
					}
					var nextHidden []string
					var visibilityChanged bool
					hiddenModels, nextHidden, visibilityChanged, err = reconcileOpenLuxModelVisibility(candidateHiddenSet, state.AutoHiddenModels)
					if err == nil {
						state.AutoHiddenModels = nextHidden
						if len(disabledGroups) > 0 || visibilityChanged {
							model.RefreshPricing()
						}
					}
				}

				// 6. Identify unconfigured OpenLux groups (missing API key) for new groups,
				// new models, unserved price-updated models, or new notices.
				var allMissing []openLuxMissingKeyGroup
				if err == nil {
					knownGroups := make(map[string]bool, len(state.KnownUpstreamGroups))
					for _, g := range state.KnownUpstreamGroups {
						knownGroups[g] = true
					}
					if state.NotifiedMissingKeyHashes == nil {
						state.NotifiedMissingKeyHashes = map[string]string{}
					}
					for g := range owned {
						delete(state.NotifiedMissingKeyHashes, g)
					}

					if !baseline {
						missingModelsByGroup := map[string]map[string]bool{}
						for group := range catalog.Groups {
							if !knownGroups[group] {
								addMissingKeyGroupCandidate(missingModelsByGroup, owned, catalog, groupSupportedCount, group, "")
							}
						}
						for _, candidate := range catalog.Models {
							priceExpr := currentModelPrices[candidate.Name]
							if priceExpr == "" {
								continue
							}
							oldPriceExpr, existed := state.KnownModelPrices[candidate.Name]
							if !existed {
								for _, group := range candidate.Groups {
									addMissingKeyGroupCandidate(missingModelsByGroup, owned, catalog, groupSupportedCount, group, candidate.Name)
								}
								continue
							}
							if oldPriceExpr != priceExpr {
								hasOwnedGroup := false
								for _, group := range candidate.Groups {
									if owned[group].ChannelID != 0 {
										hasOwnedGroup = true
										break
									}
								}
								if !hasOwnedGroup {
									for _, group := range candidate.Groups {
										addMissingKeyGroupCandidate(missingModelsByGroup, owned, catalog, groupSupportedCount, group, candidate.Name)
									}
								}
							}
						}
						for _, notice := range fullNewNotices {
							lower := strings.ToLower(notice.Content)
							hasTakedown := strings.Contains(notice.Content, "下架") || strings.Contains(notice.Content, "下线") || strings.Contains(lower, "offline") || strings.Contains(lower, "deprecat")
							hasLaunchOrPrice := strings.Contains(notice.Content, "上架") || strings.Contains(notice.Content, "上线") || strings.Contains(notice.Content, "上新") ||
								strings.Contains(notice.Content, "新增") || strings.Contains(notice.Content, "价格") || strings.Contains(notice.Content, "调价") ||
								strings.Contains(notice.Content, "上调") || strings.Contains(notice.Content, "下调") || strings.Contains(lower, "price") || strings.Contains(lower, "launch")
							if hasTakedown && !hasLaunchOrPrice {
								continue
							}
							for group := range catalog.Groups {
								if strings.Contains(notice.Content, group) {
									addMissingKeyGroupCandidate(missingModelsByGroup, owned, catalog, groupSupportedCount, group, "")
								}
							}
						}

						missingGroupNames := make([]string, 0, len(missingModelsByGroup))
						for group := range missingModelsByGroup {
							missingGroupNames = append(missingGroupNames, group)
						}
						slices.Sort(missingGroupNames)
						for _, group := range missingGroupNames {
							models := make([]string, 0, len(missingModelsByGroup[group]))
							for m := range missingModelsByGroup[group] {
								models = append(models, m)
							}
							slices.Sort(models)
							entry := openLuxMissingKeyGroup{
								Group:            group,
								SourceGroupRatio: catalog.Ratios[group],
								Models:           limitTaskResultNames(models, openLuxAutoSalesResultNameCap),
							}
							allMissing = append(allMissing, entry)
							sigSum := sha256.Sum256([]byte(group + "\n" + strings.Join(models, ",")))
							sig := fmt.Sprintf("%x", sigSum)[:16]
							if state.NotifiedMissingKeyHashes[group] != sig {
								state.NotifiedMissingKeyHashes[group] = sig
								alertMissing = append(alertMissing, entry)
							}
						}
					}

					if len(state.NotifiedMissingKeyHashes) > openLuxAutoSalesStateCap {
						keys := make([]string, 0, len(state.NotifiedMissingKeyHashes))
						for k := range state.NotifiedMissingKeyHashes {
							keys = append(keys, k)
						}
						slices.Sort(keys)
						for _, k := range keys[:len(keys)-openLuxAutoSalesStateCap] {
							delete(state.NotifiedMissingKeyHashes, k)
						}
					}
				}

				if err == nil {
					for m := range addedSet {
						addedModels = append(addedModels, m)
					}
					for m := range updatedSet {
						updatedModels = append(updatedModels, m)
					}
					for m := range removedSet {
						removedModels = append(removedModels, m)
					}
					slices.Sort(publishedGroups)
					slices.Sort(addedModels)
					slices.Sort(updatedModels)
					slices.Sort(removedModels)
					slices.Sort(disabledGroups)
					slices.Sort(hiddenModels)

					nextDisabledSlice := make([]string, 0, len(nextAutoDisabled))
					for g := range nextAutoDisabled {
						nextDisabledSlice = append(nextDisabledSlice, g)
					}
					slices.Sort(nextDisabledSlice)

					nextKnownGroups := make([]string, 0, len(catalog.Groups))
					for g := range catalog.Groups {
						nextKnownGroups = append(nextKnownGroups, g)
					}
					slices.Sort(nextKnownGroups)

					state.BaselineInitialized = true
					state.LastCheckedAt = now
					state.AutoDisabledGroups = nextDisabledSlice
					state.KnownUpstreamGroups = nextKnownGroups
					state.KnownModelPrices = currentModelPrices

					noticeSummaries := make([]openLuxNoticeSummary, 0, min(len(fullNewNotices), openLuxAutoSalesResultNoticeCap))
					startIdx := max(len(fullNewNotices)-openLuxAutoSalesResultNoticeCap, 0)
					for _, item := range fullNewNotices[startIdx:] {
						noticeSummaries = append(noticeSummaries, openLuxNoticeSummary{
							PublishDate: formatAnnouncementBeijingTime(item.PublishDate),
							Type:        item.Type,
							Content:     truncateNoticePreview(item.Content, openLuxAutoSalesNoticePreviewRunes),
						})
					}

					changed := len(publishedGroups) > 0 || len(disabledGroups) > 0 || len(removedModels) > 0 ||
						len(hiddenModels) > 0 || len(allMissing) > 0 || len(fullNewNotices) > 0

					missingPreview := allMissing
					if len(missingPreview) > openLuxAutoSalesResultNameCap {
						missingPreview = missingPreview[:openLuxAutoSalesResultNameCap]
					}

					result = &openLuxAutoSalesResult{
						Version:              version,
						FetchedAt:            now,
						Baseline:             baseline,
						Changed:              changed,
						Multiplier:           cfg.Multiplier,
						GroupFactor:          cfg.GroupFactor,
						PublishedGroupsCount: len(publishedGroups),
						PublishedGroups:      limitTaskResultNames(publishedGroups, openLuxAutoSalesResultNameCap),
						AddedModelsCount:     len(addedModels),
						AddedModels:          limitTaskResultNames(addedModels, openLuxAutoSalesResultNameCap),
						UpdatedModelsCount:   len(updatedModels),
						UpdatedModels:        limitTaskResultNames(updatedModels, openLuxAutoSalesResultNameCap),
						RemovedModelsCount:   len(removedModels),
						RemovedModels:        limitTaskResultNames(removedModels, openLuxAutoSalesResultNameCap),
						DisabledGroupsCount:  len(disabledGroups),
						DisabledGroups:       limitTaskResultNames(disabledGroups, openLuxAutoSalesResultNameCap),
						HiddenModelsCount:    len(hiddenModels),
						HiddenModels:         limitTaskResultNames(hiddenModels, openLuxAutoSalesResultNameCap),
						MissingKeyCount:      len(allMissing),
						MissingKeyGroups:     missingPreview,
						NewNoticesCount:      len(fullNewNotices),
						NewNotices:           noticeSummaries,
					}
					encodedState, err = common.Marshal(state)
				}
			}
		}
	}

	if ctx.Err() != nil {
		err = common.NewMessage("OpenLux request failed; check connectivity and server credentials")
	}

	if finishErr := model.FinishOpenLuxAutoSales(task.TaskID, runnerID, string(encodedState), result, err); finishErr != nil {
		common.SysLog(common.LogText("system task %s failed to persist result: %v", task.TaskID, finishErr))
		return
	}
	if err != nil || result == nil {
		return
	}

	if len(publishedGroups) > 0 || len(disabledGroups) > 0 || len(removedModels) > 0 || len(hiddenModels) > 0 || len(alertMissing) > 0 || len(fullNewNotices) > 0 {
		notifyOpenLuxAutoSalesWatchers(cfg, publishedGroups, addedModels, updatedModels, removedModels, disabledGroups, hiddenModels, alertMissing, fullNewNotices)
	}
}

func addMissingKeyGroupCandidate(
	missingModelsByGroup map[string]map[string]bool,
	owned billing_setting.OpenLuxSales,
	catalog *openLuxCatalog,
	groupSupportedCount map[string]int,
	group, modelName string,
) {
	if owned[group].ChannelID != 0 || group == "auto" || group == "all" || !openLuxSaleGroupName.MatchString(group) {
		return
	}
	if _, inCatalog := catalog.Groups[group]; !inCatalog {
		return
	}
	if _, hasRatio := catalog.Ratios[group]; !hasRatio || groupSupportedCount[group] == 0 {
		return
	}
	if missingModelsByGroup[group] == nil {
		missingModelsByGroup[group] = map[string]bool{}
	}
	if modelName != "" {
		missingModelsByGroup[group][modelName] = true
	}
}

func removeRetiredModelsFromUnmanagedOpenLuxChannels(catalogModels map[string]openLuxModel, catalogGroups map[string]string, managedChannelIDs map[int]bool) ([]string, error) {
	var channels []model.Channel
	if err := model.DB.Where("status = ?", common.ChannelStatusEnabled).Find(&channels).Error; err != nil {
		return nil, err
	}
	removedSet := map[string]bool{}
	updatedAny := false
	for _, ch := range channels {
		if managedChannelIDs[ch.Id] || strings.TrimRight(ch.GetBaseURL(), "/") != openLuxOrigin {
			continue
		}
		if strings.TrimSpace(ch.GetModelMapping()) != "" {
			continue
		}
		current := ch.GetModels()
		remaining := make([]string, 0, len(current))
		singleGroup := strings.TrimSpace(ch.Group)
		_, knownSingleGroup := catalogGroups[singleGroup]
		if strings.Contains(singleGroup, ",") {
			knownSingleGroup = false
		}
		for _, rawName := range current {
			name := strings.TrimSpace(rawName)
			if name == "" {
				continue
			}
			upstream, exists := catalogModels[name]
			if !exists || (knownSingleGroup && !slices.Contains(upstream.Groups, singleGroup)) {
				removedSet[name] = true
				continue
			}
			remaining = append(remaining, name)
		}
		if len(remaining) == len(current) {
			continue
		}
		if len(remaining) == 0 {
			model.UpdateChannelStatus(ch.Id, "", common.ChannelStatusManuallyDisabled, "OpenLux models retired")
			updatedAny = true
			continue
		}
		joined := strings.Join(remaining, ",")
		err := model.DB.Transaction(func(tx *gorm.DB) error {
			if err := tx.Model(&model.Channel{}).Where("id = ?", ch.Id).Update("models", joined).Error; err != nil {
				return err
			}
			ch.Models = joined
			return ch.UpdateAbilities(tx)
		})
		if err != nil {
			return nil, err
		}
		updatedAny = true
	}
	if updatedAny {
		model.InitChannelCache()
		model.RefreshPricing()
	}
	out := make([]string, 0, len(removedSet))
	for m := range removedSet {
		out = append(out, m)
	}
	slices.Sort(out)
	return out, nil
}

func reconcileOpenLuxModelVisibility(candidateHidden map[string]bool, previouslyAutoHidden []string) ([]string, []string, bool, error) {
	var enabledChannels []model.Channel
	if err := model.DB.Select("id", "models").Where("status = ?", common.ChannelStatusEnabled).Find(&enabledChannels).Error; err != nil {
		return nil, nil, false, err
	}
	available := map[string]bool{}
	for _, ch := range enabledChannels {
		for _, m := range ch.GetModels() {
			if trimmed := strings.TrimSpace(m); trimmed != "" {
				available[trimmed] = true
			}
		}
	}

	nextAutoHiddenSet := map[string]bool{}
	for _, m := range previouslyAutoHidden {
		nextAutoHiddenSet[m] = true
	}

	var newlyHidden []string
	mutated := false

	for name := range candidateHidden {
		if available[name] {
			continue
		}
		res := model.DB.Model(&model.Model{}).
			Where("model_name = ? AND name_rule = ? AND status = ?", name, model.NameRuleExact, 1).
			Update("status", 0)
		if res.Error != nil {
			return nil, nil, false, res.Error
		}
		if res.RowsAffected > 0 {
			newlyHidden = append(newlyHidden, name)
			nextAutoHiddenSet[name] = true
			mutated = true
		}
	}

	for _, name := range previouslyAutoHidden {
		if !available[name] {
			continue
		}
		res := model.DB.Model(&model.Model{}).
			Where("model_name = ? AND name_rule = ? AND status = ?", name, model.NameRuleExact, 0).
			Update("status", 1)
		if res.Error != nil {
			return nil, nil, false, res.Error
		}
		delete(nextAutoHiddenSet, name)
		if res.RowsAffected > 0 {
			mutated = true
		}
	}

	if mutated {
		model.BumpSyncTopic(model.SyncTopicModels)
	}

	slices.Sort(newlyHidden)
	nextAutoHidden := make([]string, 0, len(nextAutoHiddenSet))
	for name := range nextAutoHiddenSet {
		nextAutoHidden = append(nextAutoHidden, name)
	}
	slices.Sort(nextAutoHidden)
	return newlyHidden, nextAutoHidden, mutated, nil
}

func notifyOpenLuxAutoSalesWatchers(
	cfg openLuxAutoSalesConfig,
	publishedGroups, addedModels, updatedModels, removedModels, disabledGroups, hiddenModels []string,
	missingKeys []openLuxMissingKeyGroup,
	newNotices []openLuxAnnouncementItem,
) {
	multiplierText := strconv.FormatFloat(cfg.Multiplier, 'g', -1, 64)
	factorText := strconv.FormatFloat(cfg.GroupFactor, 'g', -1, 64)

	var missingBuilder strings.Builder
	for i, item := range missingKeys {
		if i > 0 {
			missingBuilder.WriteByte('\n')
		}
		missingBuilder.WriteString("- ")
		missingBuilder.WriteString(item.Group)
		missingBuilder.WriteString(" (x")
		missingBuilder.WriteString(strconv.FormatFloat(item.SourceGroupRatio, 'g', -1, 64))
		missingBuilder.WriteByte(')')
		if len(item.Models) > 0 {
			missingBuilder.WriteString(": ")
			missingBuilder.WriteString(strings.Join(item.Models, ", "))
		}
	}
	missingText := missingBuilder.String()

	var takedownLines []string
	if len(removedModels) > 0 {
		takedownLines = append(takedownLines, "- "+strings.Join(limitTaskResultNames(removedModels, openLuxAutoSalesResultNameCap), ", "))
	}
	if len(disabledGroups) > 0 {
		takedownLines = append(takedownLines, "- groups disabled: "+strings.Join(limitTaskResultNames(disabledGroups, openLuxAutoSalesResultNameCap), ", "))
	}
	if len(hiddenModels) > 0 {
		takedownLines = append(takedownLines, "- models hidden: "+strings.Join(limitTaskResultNames(hiddenModels, openLuxAutoSalesResultNameCap), ", "))
	}
	takedownText := strings.Join(takedownLines, "\n")

	var noticeBuilder strings.Builder
	startNotice := max(len(newNotices)-5, 0)
	for i, item := range newNotices[startNotice:] {
		if i > 0 {
			noticeBuilder.WriteString("\n\n")
		}
		if ts := formatAnnouncementBeijingTime(item.PublishDate); ts != "" {
			noticeBuilder.WriteByte('[')
			noticeBuilder.WriteString(ts)
			noticeBuilder.WriteString("] ")
		}
		noticeBuilder.WriteString(truncateNoticePreview(item.Content, openLuxAutoSalesNoticePreviewRunes))
	}
	noticesText := noticeBuilder.String()

	var detailsParts []string
	if len(addedModels) > 0 {
		detailsParts = append(detailsParts, "\n+ "+strings.Join(limitTaskResultNames(addedModels, openLuxAutoSalesResultNameCap), ", "))
	}
	if len(updatedModels) > 0 {
		detailsParts = append(detailsParts, "\n~ "+strings.Join(limitTaskResultNames(updatedModels, openLuxAutoSalesResultNameCap), ", "))
	}
	detailsText := strings.Join(detailsParts, "")
	groupsText := strings.Join(limitTaskResultNames(publishedGroups, openLuxAutoSalesResultNameCap), ", ")

	service.NotifyChannelWatchers(openLuxAutoSalesNotifyType, func(lang string) (string, string) {
		var sections []string
		if missingText != "" {
			sections = append(sections, i18n.Translate(lang, i18n.MsgOpenLuxAutoSalesMissingKeySection, map[string]any{
				"Items": missingText,
			}))
		}
		if len(publishedGroups) > 0 {
			sections = append(sections, i18n.Translate(lang, i18n.MsgOpenLuxAutoSalesPublishedSection, map[string]any{
				"Multiplier":  multiplierText,
				"GroupFactor": factorText,
				"Groups":      groupsText,
				"Details":     detailsText,
			}))
		}
		if takedownText != "" {
			sections = append(sections, i18n.Translate(lang, i18n.MsgOpenLuxAutoSalesTakedownSection, map[string]any{
				"Items": takedownText,
			}))
		}
		if noticesText != "" {
			sections = append(sections, i18n.Translate(lang, i18n.MsgOpenLuxAutoSalesNoticesSection, map[string]any{
				"Items": noticesText,
			}))
		}
		return i18n.Translate(lang, i18n.MsgOpenLuxAutoSalesNotifySubject), strings.Join(sections, "\n\n")
	})
}
