package syncer_test

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/dowhaus/apprun"
	"github.com/dowhaus/gofig/internal/hasync/config"
	"github.com/dowhaus/gofig/internal/hasync/ha"
	"github.com/dowhaus/gofig/internal/hasync/syncer"
)

type fakeClient struct {
	pipelines     *ha.PipelineList
	entities      []ha.EntityEntry
	devices       []ha.DeviceEntry
	states        []ha.EntityState
	listPipeErr   error
	createPipeErr error
	updatePipeErr error
	setPrefErr    error
	listEntErr    error
	getEntErr     error
	listDevErr    error
	exposeErr     error
	aliasErr      error
	entityAreaErr error
	disabledErr   error
	deviceAreaErr error
	removeErr     error
	listStateErr  error

	appCreds          []ha.ApplicationCredential
	listAppCredsErr   error
	createAppCredErr  error
	deleteAppCredErr  error
	createdAppCreds   []ha.ApplicationCredentialInput
	deletedAppCredIDs []string

	configEntries       []ha.ConfigEntry
	flowProgress        []ha.FlowProgress
	subentries          []ha.Subentry
	configFlow          *ha.FlowResponse
	configGetResp       *ha.FlowResponse
	configGetQueue      []*ha.FlowResponse
	configSubmitResp    *ha.FlowResponse
	configSubmitQueue   []*ha.FlowResponse
	subentryFlow        *ha.FlowResponse
	subentrySubmitResp  *ha.FlowResponse
	listEntriesErr      error
	deleteEntryErr      error
	listFlowProgressErr error
	ignoreFlowErr       error
	startConfigFlowErr  error
	getConfigFlowErr    error
	submitConfigFlowErr error
	abortConfigFlowErr  error
	listSubentriesErr   error
	startSubFlowErr     error
	submitSubFlowErr    error
	abortSubFlowErr     error

	created         []ha.PipelineInput
	updated         []string
	preferred       string
	exposed         []string
	unexposed       []string
	aliases         map[string][]string
	entityAreas     map[string]*string
	entityDisabled  map[string]*string
	deviceAreas     map[string]*string
	removed         []string
	ignoredFlows    []string
	deletedEntries  []string
	submittedConfig []map[string]any
	submittedSub    []map[string]any
	abortedFlows    []string
}

func (f *fakeClient) ListPipelines(context.Context) (*ha.PipelineList, error) {
	if f.listPipeErr != nil {
		return nil, f.listPipeErr
	}
	return f.pipelines, nil
}

func (f *fakeClient) CreatePipeline(_ context.Context, p ha.PipelineInput) (*ha.Pipeline, error) {
	if f.createPipeErr != nil {
		return nil, f.createPipeErr
	}
	f.created = append(f.created, p)
	return &ha.Pipeline{
		ID:                   "id-" + p.Name,
		Name:                 p.Name,
		Language:             p.Language,
		ConversationEngine:   p.ConversationEngine,
		ConversationLanguage: p.ConversationLanguage,
		PreferLocalIntents:   p.PreferLocalIntents,
	}, nil
}

func (f *fakeClient) UpdatePipeline(_ context.Context, id string, p ha.PipelineInput) (*ha.Pipeline, error) {
	if f.updatePipeErr != nil {
		return nil, f.updatePipeErr
	}
	f.updated = append(f.updated, id)
	return &ha.Pipeline{
		ID:                   id,
		Name:                 p.Name,
		Language:             p.Language,
		ConversationEngine:   p.ConversationEngine,
		ConversationLanguage: p.ConversationLanguage,
		PreferLocalIntents:   p.PreferLocalIntents,
	}, nil
}

func (f *fakeClient) SetPreferredPipeline(_ context.Context, id string) error {
	if f.setPrefErr != nil {
		return f.setPrefErr
	}
	f.preferred = id
	return nil
}

func (f *fakeClient) ListEntities(context.Context) ([]ha.EntityEntry, error) {
	if f.listEntErr != nil {
		return nil, f.listEntErr
	}
	return f.entities, nil
}

func (f *fakeClient) GetEntity(_ context.Context, entityID string) (*ha.EntityEntry, error) {
	if f.getEntErr != nil {
		return nil, f.getEntErr
	}
	for i := range f.entities {
		if f.entities[i].EntityID == entityID {
			e := f.entities[i]
			return &e, nil
		}
	}
	return nil, errors.New("entity not found")
}

func (f *fakeClient) ExposeEntities(_ context.Context, _ []string, entityIDs []string, shouldExpose bool) error {
	if f.exposeErr != nil {
		return f.exposeErr
	}
	if shouldExpose {
		f.exposed = append(f.exposed, entityIDs...)
	} else {
		f.unexposed = append(f.unexposed, entityIDs...)
	}
	return nil
}

func (f *fakeClient) UpdateEntityAliases(_ context.Context, entityID string, aliases []string) error {
	if f.aliasErr != nil {
		return f.aliasErr
	}
	if f.aliases == nil {
		f.aliases = make(map[string][]string)
	}
	f.aliases[entityID] = aliases
	return nil
}

func (f *fakeClient) ListDevices(context.Context) ([]ha.DeviceEntry, error) {
	if f.listDevErr != nil {
		return nil, f.listDevErr
	}
	return f.devices, nil
}

func (f *fakeClient) UpdateEntityArea(_ context.Context, entityID string, areaID *string) error {
	if f.entityAreaErr != nil {
		return f.entityAreaErr
	}
	if f.entityAreas == nil {
		f.entityAreas = make(map[string]*string)
	}
	f.entityAreas[entityID] = areaID
	return nil
}

func (f *fakeClient) UpdateEntityDisabledBy(_ context.Context, entityID string, disabledBy *string) error {
	if f.disabledErr != nil {
		return f.disabledErr
	}
	if f.entityDisabled == nil {
		f.entityDisabled = make(map[string]*string)
	}
	f.entityDisabled[entityID] = disabledBy
	return nil
}

func (f *fakeClient) UpdateDeviceArea(_ context.Context, deviceID string, areaID *string) error {
	if f.deviceAreaErr != nil {
		return f.deviceAreaErr
	}
	if f.deviceAreas == nil {
		f.deviceAreas = make(map[string]*string)
	}
	f.deviceAreas[deviceID] = areaID
	return nil
}

func (f *fakeClient) RemoveEntity(_ context.Context, entityID string) error {
	if f.removeErr != nil {
		return f.removeErr
	}
	f.removed = append(f.removed, entityID)
	return nil
}

func (f *fakeClient) ListStates(context.Context) ([]ha.EntityState, error) {
	if f.listStateErr != nil {
		return nil, f.listStateErr
	}
	return f.states, nil
}

func (f *fakeClient) ListApplicationCredentials(context.Context) ([]ha.ApplicationCredential, error) {
	if f.listAppCredsErr != nil {
		return nil, f.listAppCredsErr
	}
	return f.appCreds, nil
}

func (f *fakeClient) CreateApplicationCredential(_ context.Context, cred ha.ApplicationCredentialInput) (*ha.ApplicationCredential, error) {
	if f.createAppCredErr != nil {
		return nil, f.createAppCredErr
	}
	f.createdAppCreds = append(f.createdAppCreds, cred)
	return &ha.ApplicationCredential{
		ID:           cred.Domain + "." + cred.ClientID,
		Domain:       cred.Domain,
		ClientID:     cred.ClientID,
		ClientSecret: cred.ClientSecret,
		AuthDomain:   cred.AuthDomain,
		Name:         cred.Name,
	}, nil
}

func (f *fakeClient) DeleteApplicationCredential(_ context.Context, id string) error {
	if f.deleteAppCredErr != nil {
		return f.deleteAppCredErr
	}
	f.deletedAppCredIDs = append(f.deletedAppCredIDs, id)
	return nil
}

func (f *fakeClient) ListConfigEntries(context.Context, string) ([]ha.ConfigEntry, error) {
	if f.listEntriesErr != nil {
		return nil, f.listEntriesErr
	}
	return f.configEntries, nil
}

func (f *fakeClient) DeleteConfigEntry(_ context.Context, entryID string) error {
	if f.deleteEntryErr != nil {
		return f.deleteEntryErr
	}
	f.deletedEntries = append(f.deletedEntries, entryID)
	return nil
}

func (f *fakeClient) ListConfigFlowProgress(context.Context) ([]ha.FlowProgress, error) {
	if f.listFlowProgressErr != nil {
		return nil, f.listFlowProgressErr
	}
	return f.flowProgress, nil
}

func (f *fakeClient) IgnoreConfigFlow(_ context.Context, flowID, _ string) error {
	if f.ignoreFlowErr != nil {
		return f.ignoreFlowErr
	}
	f.ignoredFlows = append(f.ignoredFlows, flowID)
	return nil
}

func (f *fakeClient) StartConfigFlow(context.Context, string) (*ha.FlowResponse, error) {
	if f.startConfigFlowErr != nil {
		return nil, f.startConfigFlowErr
	}
	return f.configFlow, nil
}

func (f *fakeClient) StartReconfigureFlow(context.Context, string, string) (*ha.FlowResponse, error) {
	if f.startConfigFlowErr != nil {
		return nil, f.startConfigFlowErr
	}
	return f.configFlow, nil
}

func (f *fakeClient) GetConfigFlow(context.Context, string) (*ha.FlowResponse, error) {
	if f.getConfigFlowErr != nil {
		return nil, f.getConfigFlowErr
	}
	if len(f.configGetQueue) > 0 {
		next := f.configGetQueue[0]
		f.configGetQueue = f.configGetQueue[1:]
		return next, nil
	}
	return f.configGetResp, nil
}

func (f *fakeClient) SubmitConfigFlow(_ context.Context, _ string, data map[string]any) (*ha.FlowResponse, error) {
	if f.submitConfigFlowErr != nil {
		return nil, f.submitConfigFlowErr
	}
	f.submittedConfig = append(f.submittedConfig, data)
	if len(f.configSubmitQueue) > 0 {
		next := f.configSubmitQueue[0]
		f.configSubmitQueue = f.configSubmitQueue[1:]
		return next, nil
	}
	return f.configSubmitResp, nil
}

func (f *fakeClient) AbortConfigFlow(_ context.Context, flowID string) error {
	f.abortedFlows = append(f.abortedFlows, flowID)
	return f.abortConfigFlowErr
}

func (f *fakeClient) ListSubentries(context.Context, string) ([]ha.Subentry, error) {
	if f.listSubentriesErr != nil {
		return nil, f.listSubentriesErr
	}
	return f.subentries, nil
}

func (f *fakeClient) StartSubentryFlow(context.Context, string, string, string) (*ha.FlowResponse, error) {
	if f.startSubFlowErr != nil {
		return nil, f.startSubFlowErr
	}
	return f.subentryFlow, nil
}

func (f *fakeClient) SubmitSubentryFlow(_ context.Context, _ string, data map[string]any) (*ha.FlowResponse, error) {
	if f.submitSubFlowErr != nil {
		return nil, f.submitSubFlowErr
	}
	f.submittedSub = append(f.submittedSub, data)
	return f.subentrySubmitResp, nil
}

func (f *fakeClient) AbortSubentryFlow(_ context.Context, flowID string) error {
	f.abortedFlows = append(f.abortedFlows, flowID)
	return f.abortSubFlowErr
}

func (f *fakeClient) Close() error { return nil }

func (f *fakeClient) CallService(context.Context, string, string, map[string]any) error { return nil }

func runSummary(t *testing.T) *apprun.Summary {
	t.Helper()
	var sum *apprun.Summary
	app := apprun.NewCLI(func(c *apprun.Cmd) func() error {
		sum = c.AddSummary("hasync")
		return func() error { return nil }
	}, "hasync", "")
	if err := app.RunArgs(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	return sum
}

type errWriter struct{}

func (errWriter) Write([]byte) (int, error) { return 0, errors.New("write failed") }

func TestNewValidation(t *testing.T) {
	t.Parallel()

	if _, err := syncer.New(nil, &config.Config{}); err == nil {
		t.Fatal("expected error for nil client")
	}
	if _, err := syncer.New(&fakeClient{}, nil); err == nil {
		t.Fatal("expected error for nil config")
	}
}

func TestDryRunAndApply(t *testing.T) {
	t.Parallel()

	cfg := &config.Config{
		Assist: &config.AssistConfig{
			PreferredPipeline: "Jarvis",
			Pipelines: []config.PipelineConfig{
				{
					Name:               "Existing",
					Language:           "en",
					ConversationEngine: "conversation.home_assistant",
					STTEngine:          new("stt.speech_to_phrase"),
					PreferLocalIntents: new(true),
				},
				{
					Name:               "InSync",
					Language:           "en",
					ConversationEngine: "conversation.home_assistant",
				},
				{
					Name:               "Jarvis",
					Language:           "en",
					ConversationEngine: "conversation.jarvis",
				},
			},
		},
		Expose: &config.ExposeConfig{
			Assistants: []string{"conversation"},
			Entities: map[string]bool{ //nolint:nosetmap // boolean expose state per entity_id, not a set
				"light.kitchen":  true,
				"sensor.sun":     false,
				"switch.in_sync": true,
				"light.missing":  true,
			},
		},
		Aliases: map[string][]string{
			"light.kitchen":  {"Kitchen", "Main Light", "Kitchen", ""},
			"switch.in_sync": {"Sync Switch"},
			"light.missing":  {"Nope"},
		},
		Cleanup: &config.CleanupConfig{
			Restored: &config.RestoredCleanupConfig{
				Platforms: []string{"esphome"},
				Patterns:  []string{"assist_satellite.*"},
			},
		},
	}

	makeClient := func() *fakeClient {
		return &fakeClient{
			pipelines: &ha.PipelineList{
				PreferredPipeline: "p-existing",
				Pipelines: []ha.Pipeline{
					{
						ID:                   "p-existing",
						Name:                 "Existing",
						Language:             "de",
						ConversationEngine:   "conversation.other",
						ConversationLanguage: "de",
						STTEngine:            nil,
						PreferLocalIntents:   false,
					},
					{
						ID:                   "p-insync",
						Name:                 "InSync",
						Language:             "en",
						ConversationEngine:   "conversation.home_assistant",
						ConversationLanguage: "en",
					},
				},
			},
			entities: []ha.EntityEntry{
				{EntityID: "light.kitchen", Platform: "hue", Aliases: []string{"Old"}},
				{EntityID: "sensor.sun", Platform: "sun", Options: &ha.EntityOptions{Conversation: &ha.ConversationOptions{ShouldExpose: new(true)}}},
				{EntityID: "switch.in_sync", Platform: "zwave", Aliases: []string{"Sync Switch"}, Options: &ha.EntityOptions{Conversation: &ha.ConversationOptions{ShouldExpose: new(true)}}},
				{EntityID: "sensor.dead_esphome", Platform: "esphome"},
				{EntityID: "assist_satellite.dead", Platform: "wyoming"},
				{EntityID: "sensor.keep_restored", Platform: "hue"},
			},
			states: []ha.EntityState{
				{EntityID: "sensor.dead_esphome", Attributes: ha.StateAttributes{Restored: true}},
				{EntityID: "assist_satellite.dead", Attributes: ha.StateAttributes{Restored: true}},
				{EntityID: "sensor.keep_restored", Attributes: ha.StateAttributes{Restored: true}},
				{EntityID: "sensor.orphan_not_in_reg", Attributes: ha.StateAttributes{Restored: true}},
				{EntityID: "light.kitchen", Attributes: ha.StateAttributes{Restored: false}},
			},
		}
	}

	// Dry-run
	var dryBuf bytes.Buffer
	dryClient := makeClient()
	sDry, err := syncer.New(dryClient, cfg, syncer.WithDiff(true), syncer.WithPrune(true), syncer.WithOutput(&dryBuf))
	if err != nil {
		t.Fatal(err)
	}
	if err := sDry.Run(context.Background()); err != nil {
		t.Fatalf("dry-run failed: %v", err)
	}
	if len(dryClient.created) != 0 || len(dryClient.updated) != 0 || dryClient.preferred != "" || len(dryClient.exposed) != 0 || len(dryClient.removed) != 0 {
		t.Fatal("dry-run should not mutate client")
	}
	out := dryBuf.String()
	for _, want := range []string{`+ pipeline "Jarvis"`, `~ pipeline "Existing"`, `~ preferred_pipeline:`, `~ expose light.kitchen: <unset> -> true`, `~ expose sensor.sun: true -> false`, `~ aliases light.kitchen:`, `- remove restored entity assist_satellite.dead`, `- remove restored entity sensor.dead_esphome`} {
		if !strings.Contains(out, want) {
			t.Fatalf("expected %q in dry-run output:\n%s", want, out)
		}
	}

	// Apply with summary
	var applyBuf bytes.Buffer
	applyClient := makeClient()
	sum := runSummary(t)
	sApply, err := syncer.New(applyClient, cfg, syncer.WithUpdate(true), syncer.WithPrune(true), syncer.WithOutput(&applyBuf), syncer.WithSummary(sum))
	if err != nil {
		t.Fatal(err)
	}
	if err := sApply.Run(context.Background()); err != nil {
		t.Fatalf("apply failed: %v", err)
	}
	if len(applyClient.created) != 1 || applyClient.created[0].Name != "Jarvis" {
		t.Fatalf("expected Jarvis created, got %+v", applyClient.created)
	}
	if len(applyClient.updated) != 1 || applyClient.updated[0] != "p-existing" {
		t.Fatalf("expected p-existing updated, got %+v", applyClient.updated)
	}
	if applyClient.preferred != "id-Jarvis" {
		t.Fatalf("expected preferred id-Jarvis, got %q", applyClient.preferred)
	}
	if len(applyClient.exposed) != 1 || applyClient.exposed[0] != "light.kitchen" {
		t.Fatalf("expected light.kitchen exposed, got %+v", applyClient.exposed)
	}
	if len(applyClient.unexposed) != 1 || applyClient.unexposed[0] != "sensor.sun" {
		t.Fatalf("expected sensor.sun unexposed, got %+v", applyClient.unexposed)
	}
	if got := applyClient.aliases["light.kitchen"]; len(got) != 2 || got[0] != "Kitchen" || got[1] != "Main Light" {
		t.Fatalf("unexpected aliases applied: %+v", got)
	}
	if len(applyClient.removed) != 2 {
		t.Fatalf("expected 2 removed entities, got %+v", applyClient.removed)
	}
	lines := strings.Join(sum.Snapshot().Lines, "\n")
	for _, want := range []string{
		`created pipeline "Jarvis"`,
		`updated pipeline "Existing"`,
		`updated preferred_pipeline ("Existing" -> "Jarvis")`,
		`updated expose light.kitchen (<unset> -> true)`,
		`updated expose sensor.sun (true -> false)`,
		`updated aliases light.kitchen ([Old] -> [Kitchen Main Light])`,
		`deleted restored entity assist_satellite.dead (platform=wyoming)`,
	} {
		if !strings.Contains(lines, want) {
			t.Fatalf("expected %q in summary lines:\n%s", want, lines)
		}
	}
	snap := sum.Snapshot()
	if snap.Counters["created"] != 1 || snap.Counters["updated"] != 5 || snap.Counters["deleted"] != 2 {
		t.Fatalf("unexpected summary counters: %+v", snap.Counters)
	}
}

func TestSyncerEdgeAndErrorPaths(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	// Assist-only run skips ListEntities; preferred by ID already in sync.
	fc := &fakeClient{
		pipelines: &ha.PipelineList{
			PreferredPipeline: "p1",
			Pipelines: []ha.Pipeline{
				{ID: "p1", Name: "One", Language: "en", ConversationEngine: "c", ConversationLanguage: "en", STTEngine: new("stt")},
			},
		},
	}
	s, _ := syncer.New(fc, &config.Config{
		Assist: &config.AssistConfig{
			PreferredPipeline: "p1",
			Pipelines: []config.PipelineConfig{
				{Name: "One", Language: "en", ConversationEngine: "c", STTEngine: new("stt")},
			},
		},
	})
	if err := s.Run(ctx); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Assist without preferred_pipeline, plus failing output writer
	sNoPref, _ := syncer.New(fc, &config.Config{
		Assist: &config.AssistConfig{
			Pipelines: []config.PipelineConfig{
				{Name: "One", Language: "de", ConversationEngine: "c"},
			},
		},
	}, syncer.WithOutput(errWriter{}))
	if err := sNoPref.Run(ctx); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Preferred pipeline by ID that differs from currentID
	sPrefByID, _ := syncer.New(&fakeClient{
		pipelines: &ha.PipelineList{
			PreferredPipeline: "p1",
			Pipelines: []ha.Pipeline{
				{ID: "p1", Name: "One"},
				{ID: "p2", Name: "Two"},
			},
		},
	}, &config.Config{
		Assist: &config.AssistConfig{PreferredPipeline: "p2"},
	})
	if err := sPrefByID.Run(ctx); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Preferred pipeline not found
	sMissingPref, _ := syncer.New(fc, &config.Config{
		Assist: &config.AssistConfig{PreferredPipeline: "missing"},
	})
	if err := sMissingPref.Run(ctx); err == nil {
		t.Fatal("expected error for missing preferred_pipeline")
	}

	// Strict mode fails on missing expose/aliases entity
	fcEnt := &fakeClient{entities: []ha.EntityEntry{}}
	sStrictExpose, _ := syncer.New(fcEnt, &config.Config{
		Expose: &config.ExposeConfig{Assistants: []string{"conversation"}, Entities: map[string]bool{"light.x": true}}, //nolint:nosetmap // boolean expose state
	}, syncer.WithStrict(true))
	if err := sStrictExpose.Run(ctx); err == nil {
		t.Fatal("expected strict error for missing expose entity")
	}
	sStrictAlias, _ := syncer.New(fcEnt, &config.Config{
		Aliases: map[string][]string{"light.x": {"X"}},
	}, syncer.WithStrict(true))
	if err := sStrictAlias.Run(ctx); err == nil {
		t.Fatal("expected strict error for missing alias entity")
	}

	// Error propagation from client calls
	boom := errors.New("boom")
	errCases := []struct {
		name string
		fc   *fakeClient
		cfg  *config.Config
	}{
		{
			name: "ListPipelines",
			fc:   &fakeClient{listPipeErr: boom},
			cfg:  &config.Config{Assist: &config.AssistConfig{}},
		},
		{
			name: "CreatePipeline",
			fc:   &fakeClient{pipelines: &ha.PipelineList{}, createPipeErr: boom},
			cfg:  &config.Config{Assist: &config.AssistConfig{Pipelines: []config.PipelineConfig{{Name: "a", Language: "en", ConversationEngine: "c"}}}},
		},
		{
			name: "UpdatePipeline",
			fc:   &fakeClient{pipelines: &ha.PipelineList{Pipelines: []ha.Pipeline{{ID: "1", Name: "a", Language: "de"}}}, updatePipeErr: boom},
			cfg:  &config.Config{Assist: &config.AssistConfig{Pipelines: []config.PipelineConfig{{Name: "a", Language: "en", ConversationEngine: "c"}}}},
		},
		{
			name: "SetPreferredPipeline",
			fc:   &fakeClient{pipelines: &ha.PipelineList{PreferredPipeline: "other", Pipelines: []ha.Pipeline{{ID: "1", Name: "a"}}}, setPrefErr: boom},
			cfg:  &config.Config{Assist: &config.AssistConfig{PreferredPipeline: "a"}},
		},
		{
			name: "ListEntities",
			fc:   &fakeClient{listEntErr: boom},
			cfg:  &config.Config{Aliases: map[string][]string{"a.b": {"A"}}},
		},
		{
			name: "GetEntity",
			fc:   &fakeClient{entities: []ha.EntityEntry{{EntityID: "a.b"}}, getEntErr: boom},
			cfg:  &config.Config{Aliases: map[string][]string{"a.b": {"A"}}},
		},
		{
			name: "ExposeEntities",
			fc:   &fakeClient{entities: []ha.EntityEntry{{EntityID: "a.b"}}, exposeErr: boom},
			cfg:  &config.Config{Expose: &config.ExposeConfig{Assistants: []string{"conversation"}, Entities: map[string]bool{"a.b": true}}}, //nolint:nosetmap // boolean expose state
		},
		{
			name: "UnexposeEntities",
			fc:   &fakeClient{entities: []ha.EntityEntry{{EntityID: "a.b"}}, exposeErr: boom},
			cfg:  &config.Config{Expose: &config.ExposeConfig{Assistants: []string{"conversation"}, Entities: map[string]bool{"a.b": false}}}, //nolint:nosetmap // boolean expose state
		},
		{
			name: "UpdateEntityAliases",
			fc:   &fakeClient{entities: []ha.EntityEntry{{EntityID: "a.b"}}, aliasErr: boom},
			cfg:  &config.Config{Aliases: map[string][]string{"a.b": {"A"}}},
		},
		{
			name: "ListStates",
			fc:   &fakeClient{entities: []ha.EntityEntry{}, listStateErr: boom},
			cfg:  &config.Config{Cleanup: &config.CleanupConfig{Restored: &config.RestoredCleanupConfig{Platforms: []string{"esphome"}}}},
		},
		{
			name: "RemoveEntity",
			fc:   &fakeClient{entities: []ha.EntityEntry{{EntityID: "a.b", Platform: "esphome"}}, states: []ha.EntityState{{EntityID: "a.b", Attributes: ha.StateAttributes{Restored: true}}}, removeErr: boom},
			cfg:  &config.Config{Cleanup: &config.CleanupConfig{Restored: &config.RestoredCleanupConfig{Platforms: []string{"esphome"}}}},
		},
	}
	for _, tc := range errCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			su, _ := syncer.New(tc.fc, tc.cfg, syncer.WithUpdate(true), syncer.WithPrune(true))
			if err := su.Run(ctx); !errors.Is(err, boom) {
				t.Fatalf("expected boom error, got %v", err)
			}
		})
	}
}

func TestIntegrationsAndSubentries(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	// Integration already exists (empty title & matching title)
	fc1 := &fakeClient{
		configEntries: []ha.ConfigEntry{{EntryID: "e1", Domain: "wyoming", Title: "192.168.70.4:10300"}},
	}
	s1, _ := syncer.New(fc1, &config.Config{
		Integrations: []config.IntegrationConfig{
			{Domain: "wyoming"},
			{Domain: "wyoming", Title: "192.168.70.4:10300"},
		},
	})
	if err := s1.Run(ctx); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Integration missing: dry-run then update
	fc2 := &fakeClient{
		configEntries:    []ha.ConfigEntry{{EntryID: "e0", Domain: "wyoming", Title: "other"}},
		configFlow:       &ha.FlowResponse{FlowID: "f1", Type: "form"},
		configSubmitResp: &ha.FlowResponse{FlowID: "f1", Type: "create_entry"},
	}
	cfgInt := &config.Config{
		Integrations: []config.IntegrationConfig{
			{Domain: "wyoming", Title: "192.168.70.4:10300", Data: map[string]any{"host": "192.168.70.4", "port": 10300}},
		},
	}
	var out bytes.Buffer
	sDry, _ := syncer.New(fc2, cfgInt, syncer.WithOutput(&out))
	if err := sDry.Run(ctx); err != nil || !strings.Contains(out.String(), "+ integration wyoming (192.168.70.4:10300)") {
		t.Fatalf("dry-run integration failed: out=%q err=%v", out.String(), err)
	}
	sUpd, _ := syncer.New(fc2, cfgInt, syncer.WithUpdate(true))
	if err := sUpd.Run(ctx); err != nil || len(fc2.submittedConfig) != 1 {
		t.Fatalf("update integration failed: submitted=%v err=%v", fc2.submittedConfig, err)
	}

	// Multi-step integration (e.g. music_assistant: on_supervisor -> confirm(nil) -> manual -> auth(external) -> finish_auth(external_done) -> create_entry)
	cfgMulti := &config.Config{
		Integrations: []config.IntegrationConfig{{
			Domain: "music_assistant",
			Title:  "Music Assistant",
			Steps: map[string]map[string]any{
				"on_supervisor": {"use_app": false},
				"confirm":       nil,
				"manual":        {"url": "https://music.dowhaus.com"},
				"auth":          {"code": "ma-tok"},
			},
		}},
	}
	fcMulti := &fakeClient{
		configFlow: &ha.FlowResponse{FlowID: "ma1", Type: "form", StepID: "on_supervisor"},
		configSubmitQueue: []*ha.FlowResponse{
			{FlowID: "ma1", Type: "form", StepID: "confirm"},
			{FlowID: "ma1", Type: "form", StepID: "manual"},
			{FlowID: "ma1", Type: "external", StepID: "auth"},
			{FlowID: "ma1", Type: "external_done", StepID: "finish_auth"},
		},
		configGetResp: &ha.FlowResponse{FlowID: "ma1", Type: "create_entry"},
	}
	sMulti, _ := syncer.New(fcMulti, cfgMulti, syncer.WithUpdate(true))
	if err := sMulti.Run(ctx); err != nil || len(fcMulti.submittedConfig) != 4 ||
		fcMulti.submittedConfig[0]["use_app"] != false ||
		fcMulti.submittedConfig[1] == nil ||
		fcMulti.submittedConfig[2]["url"] != "https://music.dowhaus.com" ||
		fcMulti.submittedConfig[3]["code"] != "ma-tok" {
		t.Fatalf("multi-step integration failed: submitted=%v err=%v", fcMulti.submittedConfig, err)
	}

	// Multi-step error paths
	boomMulti := errors.New("multi boom")
	multiErrCases := []struct {
		name string
		fc   *fakeClient
	}{
		{
			name: "step errors",
			fc: &fakeClient{
				configFlow: &ha.FlowResponse{FlowID: "m1", Type: "form", StepID: "manual", Errors: map[string]string{"base": "cannot_connect"}},
			},
		},
		{
			name: "external_done get error",
			fc: &fakeClient{
				configFlow:       &ha.FlowResponse{FlowID: "m2", Type: "external_done", StepID: "finish_auth"},
				getConfigFlowErr: boomMulti,
			},
		},
		{
			name: "unconfigured step",
			fc: &fakeClient{
				configFlow: &ha.FlowResponse{FlowID: "m3", Type: "form", StepID: "unknown_step"},
			},
		},
		{
			name: "submit step error",
			fc: &fakeClient{
				configFlow:          &ha.FlowResponse{FlowID: "m4", Type: "form", StepID: "manual"},
				submitConfigFlowErr: boomMulti,
			},
		},
		{
			name: "aborted by HA",
			fc: &fakeClient{
				configFlow: &ha.FlowResponse{FlowID: "m5", Type: "abort", StepID: "finish_auth", Reason: "auth_failed"},
			},
		},
		{
			name: "unexpected step type",
			fc: &fakeClient{
				configFlow: &ha.FlowResponse{FlowID: "m6", Type: "unknown", StepID: "install_app"},
			},
		},
		{
			name: "exceeded max steps",
			fc: &fakeClient{
				configFlow:       &ha.FlowResponse{FlowID: "m7", Type: "form", StepID: "manual"},
				configSubmitResp: &ha.FlowResponse{FlowID: "m7", Type: "form", StepID: "manual"},
			},
		},
	}
	for _, tc := range multiErrCases {
		t.Run("multi_"+tc.name, func(t *testing.T) {
			sErr, _ := syncer.New(tc.fc, cfgMulti, syncer.WithUpdate(true))
			if err := sErr.Run(ctx); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}

	// Integration reconfigure: up to date -> aborts flow
	cfgRecSame := &config.Config{
		Integrations: []config.IntegrationConfig{{
			Domain: "mealie", Title: "Mealie", Reconfigure: true,
			Data: map[string]any{"url": "https://mealie.dowhaus.com"},
		}},
	}
	fcRecSame := &fakeClient{
		configEntries: []ha.ConfigEntry{{EntryID: "m1", Domain: "mealie", Title: "Mealie", State: "loaded"}},
		configFlow:    &ha.FlowResponse{FlowID: "rf1", DataSchema: []ha.FlowField{{Name: "url", Default: "https://mealie.dowhaus.com"}}},
	}
	sRecSame, _ := syncer.New(fcRecSame, cfgRecSame, syncer.WithUpdate(true))
	if err := sRecSame.Run(ctx); err != nil || len(fcRecSame.abortedFlows) != 1 || len(fcRecSame.submittedConfig) != 0 {
		t.Fatalf("reconfigure up-to-date failed: aborted=%v submitted=%v err=%v", fcRecSame.abortedFlows, fcRecSame.submittedConfig, err)
	}

	// Integration reconfigure: loaded entry ignores fields without default/suggested_value
	cfgRecSecret := &config.Config{
		Integrations: []config.IntegrationConfig{{
			Domain: "mealie", Title: "Mealie", Reconfigure: true,
			Data: map[string]any{"host": "https://mealie.dowhaus.com", "api_token": "tok"},
		}},
	}
	fcRecSecret := &fakeClient{
		configEntries: []ha.ConfigEntry{{EntryID: "m1", Domain: "mealie", Title: "Mealie", State: "loaded"}},
		configFlow: &ha.FlowResponse{
			FlowID: "rf-sec",
			DataSchema: []ha.FlowField{
				{Name: "host"},
				{Name: "api_token"},
				{Name: "verify_ssl", Default: true},
			},
		},
	}
	sRecSecret, _ := syncer.New(fcRecSecret, cfgRecSecret, syncer.WithUpdate(true))
	if err := sRecSecret.Run(ctx); err != nil || len(fcRecSecret.abortedFlows) != 1 || len(fcRecSecret.submittedConfig) != 0 {
		t.Fatalf("reconfigure loaded secret-only failed: aborted=%v submitted=%v err=%v", fcRecSecret.abortedFlows, fcRecSecret.submittedConfig, err)
	}

	// Integration reconfigure: loaded entry still drifts on field with known live value
	cfgRecKnownDrift := &config.Config{
		Integrations: []config.IntegrationConfig{{
			Domain: "mealie", Title: "Mealie", Reconfigure: true,
			Data: map[string]any{"host": "https://mealie.dowhaus.com", "verify_ssl": false},
		}},
	}
	fcRecKnownDrift := &fakeClient{
		configEntries: []ha.ConfigEntry{{EntryID: "m1", Domain: "mealie", Title: "Mealie", State: "loaded"}},
		configFlow: &ha.FlowResponse{
			FlowID: "rf-known",
			DataSchema: []ha.FlowField{
				{Name: "host"},
				{Name: "verify_ssl", Default: true},
			},
		},
		configSubmitResp: &ha.FlowResponse{FlowID: "rf-known", Type: "abort", Reason: "reconfigure_successful"},
	}
	out.Reset()
	sRecKnownDry, _ := syncer.New(fcRecKnownDrift, cfgRecKnownDrift, syncer.WithOutput(&out))
	if err := sRecKnownDry.Run(ctx); err != nil || !strings.Contains(out.String(), "~ integration mealie (Mealie): verify_ssl") {
		t.Fatalf("reconfigure loaded known drift failed: out=%q err=%v", out.String(), err)
	}

	// Integration reconfigure: drifted dry-run then update
	cfgRecDiff := &config.Config{
		Integrations: []config.IntegrationConfig{{
			Domain: "mealie", Title: "Mealie", Reconfigure: true,
			Data: map[string]any{"url": "https://mealie.dowhaus.com", "api_token": "tok"},
		}},
	}
	fcRecDiff := &fakeClient{
		configEntries:    []ha.ConfigEntry{{EntryID: "m1", Domain: "mealie", Title: "Mealie", State: "setup_error"}},
		configFlow:       &ha.FlowResponse{FlowID: "rf2", DataSchema: []ha.FlowField{{Name: "url", Default: "http://old"}}},
		configSubmitResp: &ha.FlowResponse{FlowID: "rf2", Type: "abort", Reason: "reconfigure_successful"},
	}
	out.Reset()
	sRecDry, _ := syncer.New(fcRecDiff, cfgRecDiff, syncer.WithOutput(&out))
	if err := sRecDry.Run(ctx); err != nil || !strings.Contains(out.String(), "~ integration mealie (Mealie):") {
		t.Fatalf("reconfigure dry-run failed: out=%q err=%v", out.String(), err)
	}
	sRecUpd, _ := syncer.New(fcRecDiff, cfgRecDiff, syncer.WithUpdate(true))
	if err := sRecUpd.Run(ctx); err != nil || len(fcRecDiff.submittedConfig) != 1 || fcRecDiff.submittedConfig[0]["api_token"] != "tok" {
		t.Fatalf("reconfigure update failed: submitted=%v err=%v", fcRecDiff.submittedConfig, err)
	}

	// Integration reconfigure error paths
	boomRec := errors.New("boom")
	disabledByUser := "user"
	recErrCases := []struct {
		name string
		fc   *fakeClient
	}{
		{
			name: "disabled entry",
			fc:   &fakeClient{configEntries: []ha.ConfigEntry{{EntryID: "m1", Domain: "mealie", Title: "Mealie", State: "not_loaded", DisabledBy: &disabledByUser}}},
		},
		{
			name: "start reconfigure flow",
			fc:   &fakeClient{configEntries: []ha.ConfigEntry{{EntryID: "m1", Domain: "mealie", Title: "Mealie"}}, startConfigFlowErr: boomRec},
		},
		{
			name: "submit reconfigure flow",
			fc:   &fakeClient{configEntries: []ha.ConfigEntry{{EntryID: "m1", Domain: "mealie", Title: "Mealie"}}, configFlow: &ha.FlowResponse{FlowID: "rf3"}, submitConfigFlowErr: boomRec},
		},
		{
			name: "reconfigure flow errors",
			fc:   &fakeClient{configEntries: []ha.ConfigEntry{{EntryID: "m1", Domain: "mealie", Title: "Mealie"}}, configFlow: &ha.FlowResponse{FlowID: "rf4"}, configSubmitResp: &ha.FlowResponse{FlowID: "rf4", Type: "form", Errors: map[string]string{"url": "invalid"}}},
		},
		{
			name: "reconfigure flow unexpected abort reason",
			fc:   &fakeClient{configEntries: []ha.ConfigEntry{{EntryID: "m1", Domain: "mealie", Title: "Mealie"}}, configFlow: &ha.FlowResponse{FlowID: "rf5"}, configSubmitResp: &ha.FlowResponse{FlowID: "rf5", Type: "abort", Reason: "wrong_account"}},
		},
	}
	for _, tc := range recErrCases {
		t.Run(tc.name, func(t *testing.T) {
			sErr, _ := syncer.New(tc.fc, cfgRecDiff, syncer.WithUpdate(true))
			if err := sErr.Run(ctx); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}

	// Subentry up to date -> aborts flow
	fc3 := &fakeClient{
		configEntries: []ha.ConfigEntry{{EntryID: "e1", Domain: "litellm", Title: "llm.dowhaus.com"}},
		subentries:    []ha.Subentry{{SubentryID: "s1", SubentryType: "conversation", Title: "jarvis"}},
		subentryFlow: &ha.FlowResponse{
			FlowID: "sf1",
			DataSchema: []ha.FlowField{
				{Name: "model", Default: "jarvis"},
				{Name: "prompt", Description: &ha.FlowFieldDescription{SuggestedValue: "hi"}},
			},
		},
	}
	cfgSubSame := &config.Config{
		Subentries: []config.SubentryConfig{{
			Domain: "litellm", EntryTitle: "llm.dowhaus.com", Type: "conversation", Title: "jarvis",
			Data: map[string]any{"model": "jarvis", "prompt": "hi"},
		}},
	}
	sSubSame, _ := syncer.New(fc3, cfgSubSame, syncer.WithUpdate(true))
	if err := sSubSame.Run(ctx); err != nil || len(fc3.abortedFlows) != 1 || len(fc3.submittedSub) != 0 {
		t.Fatalf("expected no-op subentry abort: aborted=%v submitted=%v err=%v", fc3.abortedFlows, fc3.submittedSub, err)
	}

	// Subentry drifted: dry-run then update
	fc4 := &fakeClient{
		configEntries:      []ha.ConfigEntry{{EntryID: "e1", Domain: "litellm", Title: "llm.dowhaus.com"}},
		subentries:         []ha.Subentry{{SubentryID: "s1", SubentryType: "conversation", Title: "jarvis"}},
		subentryFlow:       &ha.FlowResponse{FlowID: "sf2", DataSchema: []ha.FlowField{{Name: "model", Default: "jarvis"}, {Name: "prompt", Description: &ha.FlowFieldDescription{SuggestedValue: "old"}}}},
		subentrySubmitResp: &ha.FlowResponse{FlowID: "sf2", Type: "create_entry"},
	}
	cfgSubDiff := &config.Config{
		Subentries: []config.SubentryConfig{{
			Domain: "litellm", Type: "conversation", Title: "jarvis",
			Data: map[string]any{"prompt": "new"},
		}},
	}
	// Unmarshalable value triggers jsonValuesEqual error branch -> treated as drifted
	cfgSubUnmarshalable := &config.Config{
		Subentries: []config.SubentryConfig{{
			Domain: "litellm", Type: "conversation", Title: "jarvis",
			Data: map[string]any{"prompt": func() {}},
		}},
	}
	sSubBadVal, _ := syncer.New(fc4, cfgSubUnmarshalable)
	if err := sSubBadVal.Run(ctx); err != nil {
		t.Fatalf("dry-run unmarshalable value failed: %v", err)
	}
	out.Reset()
	sSubDry, _ := syncer.New(fc4, cfgSubDiff, syncer.WithOutput(&out))
	if err := sSubDry.Run(ctx); err != nil || !strings.Contains(out.String(), "~ subentry litellm/jarvis: prompt") {
		t.Fatalf("dry-run subentry failed: out=%q err=%v", out.String(), err)
	}
	sSubUpd, _ := syncer.New(fc4, cfgSubDiff, syncer.WithUpdate(true))
	if err := sSubUpd.Run(ctx); err != nil || len(fc4.submittedSub) != 1 || fc4.submittedSub[0]["model"] != "jarvis" {
		t.Fatalf("update subentry failed: submitted=%v err=%v", fc4.submittedSub, err)
	}

	// Error paths for integrations & subentries
	boom := errors.New("boom")
	errCases := []struct {
		name string
		fc   *fakeClient
		cfg  *config.Config
	}{
		{
			name: "ListConfigEntries integration",
			fc:   &fakeClient{listEntriesErr: boom},
			cfg:  cfgInt,
		},
		{
			name: "StartConfigFlow",
			fc:   &fakeClient{startConfigFlowErr: boom},
			cfg:  cfgInt,
		},
		{
			name: "SubmitConfigFlow",
			fc:   &fakeClient{configFlow: &ha.FlowResponse{FlowID: "f1"}, submitConfigFlowErr: boom, abortConfigFlowErr: boom},
			cfg:  cfgInt,
		},
		{
			name: "ConfigFlow errors",
			fc:   &fakeClient{configFlow: &ha.FlowResponse{FlowID: "f1"}, configSubmitResp: &ha.FlowResponse{FlowID: "f1", Type: "form", Errors: map[string]string{"host": "bad"}}},
			cfg:  cfgInt,
		},
		{
			name: "ListConfigEntries subentry",
			fc:   &fakeClient{listEntriesErr: boom},
			cfg:  cfgSubDiff,
		},
		{
			name: "Missing entry",
			fc:   &fakeClient{},
			cfg:  cfgSubDiff,
		},
		{
			name: "Missing entry by title",
			fc:   &fakeClient{configEntries: []ha.ConfigEntry{{EntryID: "e1", Title: "other"}}},
			cfg:  cfgSubSame,
		},
		{
			name: "ListSubentries",
			fc:   &fakeClient{configEntries: []ha.ConfigEntry{{EntryID: "e1"}}, listSubentriesErr: boom},
			cfg:  cfgSubDiff,
		},
		{
			name: "Missing subentry",
			fc:   &fakeClient{configEntries: []ha.ConfigEntry{{EntryID: "e1"}}},
			cfg:  cfgSubDiff,
		},
		{
			name: "StartSubentryFlow",
			fc:   &fakeClient{configEntries: []ha.ConfigEntry{{EntryID: "e1"}}, subentries: []ha.Subentry{{SubentryID: "s1", SubentryType: "conversation", Title: "jarvis"}}, startSubFlowErr: boom},
			cfg:  cfgSubDiff,
		},
		{
			name: "SubmitSubentryFlow",
			fc:   &fakeClient{configEntries: []ha.ConfigEntry{{EntryID: "e1"}}, subentries: []ha.Subentry{{SubentryID: "s1", SubentryType: "conversation", Title: "jarvis"}}, subentryFlow: &ha.FlowResponse{FlowID: "sf"}, submitSubFlowErr: boom, abortSubFlowErr: boom},
			cfg:  cfgSubDiff,
		},
		{
			name: "SubentryFlow errors",
			fc:   &fakeClient{configEntries: []ha.ConfigEntry{{EntryID: "e1"}}, subentries: []ha.Subentry{{SubentryID: "s1", SubentryType: "conversation", Title: "jarvis"}}, subentryFlow: &ha.FlowResponse{FlowID: "sf"}, subentrySubmitResp: &ha.FlowResponse{FlowID: "sf", Errors: map[string]string{"prompt": "bad"}}},
			cfg:  cfgSubDiff,
		},
	}
	for _, tc := range errCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			su, _ := syncer.New(tc.fc, tc.cfg, syncer.WithUpdate(true))
			if err := su.Run(ctx); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}
}

func TestReconcileAreas(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	kitchen := "kitchen"
	outside := "outside"
	dev1 := "dev-met"

	// Dry-run and in-sync + missing entity (non-strict)
	fc := &fakeClient{
		entities: []ha.EntityEntry{
			{EntityID: "light.kitchen", AreaID: &kitchen},
			{EntityID: "weather.forecast_home", DeviceID: &dev1},
			{EntityID: "sensor.unlocated"},
		},
		devices: []ha.DeviceEntry{
			{ID: dev1, AreaID: &kitchen},
		},
	}
	cfg := &config.Config{
		Areas: map[string]string{
			"light.kitchen":         "kitchen",
			"weather.forecast_home": "outside",
			"sensor.unlocated":      "outside",
			"sensor.missing":        "outside",
		},
	}
	var out bytes.Buffer
	s, err := syncer.New(fc, cfg, syncer.WithDiff(true), syncer.WithOutput(&out))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Run(ctx); err != nil {
		t.Fatalf("dry-run Run failed: %v", err)
	}
	if !strings.Contains(out.String(), `~ area weather.forecast_home: "kitchen" -> "outside"`) || len(fc.entityAreas) != 0 {
		t.Fatalf("unexpected dry-run output=%q entityAreas=%v", out.String(), fc.entityAreas)
	}

	// Update: entity update succeeds for sensor.unlocated, falls back to device update for weather.forecast_home
	fc.entityAreaErr = nil
	sUpd, _ := syncer.New(fc, &config.Config{
		Areas: map[string]string{"sensor.unlocated": "outside"},
	}, syncer.WithUpdate(true))
	if err := sUpd.Run(ctx); err != nil {
		t.Fatalf("entity area update failed: %v", err)
	}
	if fc.entityAreas["sensor.unlocated"] == nil || *fc.entityAreas["sensor.unlocated"] != outside {
		t.Fatalf("expected entity area outside, got %v", fc.entityAreas)
	}

	// Device fallback when entity update errors
	fc2 := &fakeClient{
		entities:      []ha.EntityEntry{{EntityID: "weather.forecast_home", DeviceID: &dev1}},
		devices:       []ha.DeviceEntry{{ID: dev1, AreaID: &kitchen}},
		entityAreaErr: errors.New("set on device instead"),
	}
	sDev, _ := syncer.New(fc2, &config.Config{
		Areas: map[string]string{"weather.forecast_home": "outside"},
	}, syncer.WithUpdate(true))
	if err := sDev.Run(ctx); err != nil {
		t.Fatalf("device fallback failed: %v", err)
	}
	if fc2.deviceAreas[dev1] == nil || *fc2.deviceAreas[dev1] != outside {
		t.Fatalf("expected device area outside, got %v", fc2.deviceAreas)
	}

	// Error paths: ListDevices, strict missing entity, entity update error without device
	if err := func() error {
		su, _ := syncer.New(&fakeClient{listDevErr: errors.New("dev boom")}, cfg)
		return su.Run(ctx)
	}(); err == nil {
		t.Fatal("expected ListDevices error")
	}
	if err := func() error {
		su, _ := syncer.New(fc, &config.Config{Areas: map[string]string{"sensor.missing": "outside"}}, syncer.WithStrict(true))
		return su.Run(ctx)
	}(); err == nil {
		t.Fatal("expected strict missing entity error")
	}
	if err := func() error {
		su, _ := syncer.New(&fakeClient{
			entities:      []ha.EntityEntry{{EntityID: "sensor.x"}},
			entityAreaErr: errors.New("boom"),
		}, &config.Config{Areas: map[string]string{"sensor.x": "outside"}}, syncer.WithUpdate(true))
		return su.Run(ctx)
	}(); err == nil {
		t.Fatal("expected entityAreaErr when no deviceID")
	}
}

func TestReconcileDiscovery(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	flows := []ha.FlowProgress{
		{FlowID: "f-ign", Handler: "enphase_envoy", Context: ha.FlowContext{Source: "zeroconf", TitlePlaceholders: map[string]string{"name": "Envoy 123"}}},
		{FlowID: "f-new", Handler: "cast", Context: ha.FlowContext{Source: "zeroconf"}},
	}
	entries := []ha.ConfigEntry{
		{EntryID: "e-sys", Domain: "analytics", Source: "system", State: "loaded"},
		{EntryID: "e-ign", Domain: "dlna_dmr", Source: "ignore", State: "loaded"},
		{EntryID: "e-mng", Domain: "mealie", Title: "Mealie", Source: "user", State: "loaded"},
		{EntryID: "e-ign-rule", Domain: "enphase_envoy", Title: "Envoy 123", Source: "zeroconf", State: "setup_in_progress"},
		{EntryID: "e-unmng", Domain: "apple_tv", Title: "Family Room", Source: "zeroconf", State: "setup_in_progress"},
	}
	cfg := &config.Config{
		Integrations:    []config.IntegrationConfig{{Domain: "mealie", Title: "Mealie"}},
		Ignore:          []config.IgnoreFlowConfig{{Domain: "other"}, {Domain: "enphase_envoy", Title: "Envoy 123"}},
		ReportUnmanaged: true,
	}

	// Dry-run reports ignore drift, discovered, and unmanaged without mutating
	fcDry := &fakeClient{flowProgress: flows, configEntries: entries}
	var outDry bytes.Buffer
	sumDry := runSummary(t)
	sDry, err := syncer.New(fcDry, cfg, syncer.WithDiff(true), syncer.WithOutput(&outDry), syncer.WithSummary(sumDry))
	if err != nil {
		t.Fatal(err)
	}
	if err := sDry.Run(ctx); err != nil {
		t.Fatalf("dry-run failed: %v", err)
	}
	if sDry.Counter("drift") == 0 {
		t.Fatalf("expected non-zero drift counter")
	}
	gotDry := outDry.String()
	if !strings.Contains(gotDry, "x ignore discovery enphase_envoy (Envoy 123)") ||
		!strings.Contains(gotDry, "? discovered cast (source=zeroconf)") ||
		!strings.Contains(gotDry, "? unmanaged integration apple_tv (Family Room)") ||
		strings.Contains(gotDry, "unmanaged integration mealie") ||
		len(fcDry.ignoredFlows) != 0 {
		t.Fatalf("unexpected dry-run output=%q ignored=%v", gotDry, fcDry.ignoredFlows)
	}

	// Update ignores matching flow
	fcUpd := &fakeClient{flowProgress: flows, configEntries: entries}
	sUpd, _ := syncer.New(fcUpd, cfg, syncer.WithUpdate(true))
	if err := sUpd.Run(ctx); err != nil {
		t.Fatalf("update failed: %v", err)
	}
	if len(fcUpd.ignoredFlows) != 1 || fcUpd.ignoredFlows[0] != "f-ign" {
		t.Fatalf("expected [f-ign] ignored, got %v", fcUpd.ignoredFlows)
	}

	// Ignore-only config skips unmanaged entry listing
	fcOnly := &fakeClient{flowProgress: flows, listEntriesErr: errors.New("should not be called")}
	sOnly, _ := syncer.New(fcOnly, &config.Config{Ignore: []config.IgnoreFlowConfig{{Domain: "enphase_envoy"}}}, syncer.WithUpdate(true))
	if err := sOnly.Run(ctx); err != nil {
		t.Fatalf("ignore-only run failed: %v", err)
	}

	// Error paths
	errCfg := &config.Config{Ignore: cfg.Ignore, ReportUnmanaged: true}
	if err := func() error {
		s, _ := syncer.New(&fakeClient{listFlowProgressErr: errors.New("flow boom")}, errCfg)
		return s.Run(ctx)
	}(); err == nil {
		t.Fatal("expected listFlowProgressErr")
	}
	if err := func() error {
		s, _ := syncer.New(&fakeClient{flowProgress: flows, ignoreFlowErr: errors.New("ignore boom")}, errCfg, syncer.WithUpdate(true))
		return s.Run(ctx)
	}(); err == nil {
		t.Fatal("expected ignoreFlowErr")
	}
	if err := func() error {
		s, _ := syncer.New(&fakeClient{flowProgress: flows, listEntriesErr: errors.New("entries boom")}, errCfg, syncer.WithUpdate(true))
		return s.Run(ctx)
	}(); err == nil {
		t.Fatal("expected listEntriesErr")
	}
}

func TestApplicationCredentialsReconcile(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	// Create (dry-run then update) + verify client_secret is never printed
	createCfg := &config.Config{
		ApplicationCredentials: []config.ApplicationCredentialConfig{
			{Domain: "home_connect", Name: "Home Assistant", ClientID: "cid-1", ClientSecret: "super-secret-value"},
		},
	}
	fcDry := &fakeClient{}
	var outDry bytes.Buffer
	sumDry := runSummary(t)
	sDry, err := syncer.New(fcDry, createCfg, syncer.WithDiff(true), syncer.WithOutput(&outDry), syncer.WithSummary(sumDry))
	if err != nil {
		t.Fatal(err)
	}
	if err := sDry.Run(ctx); err != nil {
		t.Fatalf("dry-run failed: %v", err)
	}
	if !strings.Contains(outDry.String(), "+ application_credential home_connect (Home Assistant)") ||
		strings.Contains(outDry.String(), "super-secret-value") ||
		len(fcDry.createdAppCreds) != 0 {
		t.Fatalf("unexpected dry-run output=%q created=%+v", outDry.String(), fcDry.createdAppCreds)
	}

	fcCreate := &fakeClient{}
	sCreate, _ := syncer.New(fcCreate, createCfg, syncer.WithUpdate(true))
	if err := sCreate.Run(ctx); err != nil {
		t.Fatalf("create failed: %v", err)
	}
	if len(fcCreate.createdAppCreds) != 1 || fcCreate.createdAppCreds[0].ClientID != "cid-1" || sCreate.Counter("created") != 1 {
		t.Fatalf("unexpected created creds: %+v", fcCreate.createdAppCreds)
	}

	// Already in sync (no drift)
	fcSync := &fakeClient{
		appCreds: []ha.ApplicationCredential{
			{ID: "home_connect.cid-1", Domain: "home_connect", Name: "Home Assistant", ClientID: "cid-1", ClientSecret: "super-secret-value"},
		},
	}
	sSync, _ := syncer.New(fcSync, createCfg, syncer.WithUpdate(true))
	if err := sSync.Run(ctx); err != nil {
		t.Fatalf("in-sync failed: %v", err)
	}
	if sSync.Counter("drift") != 0 || len(fcSync.createdAppCreds) != 0 || len(fcSync.deletedAppCredIDs) != 0 {
		t.Fatalf("expected no changes, got drift=%d created=%v deleted=%v", sSync.Counter("drift"), fcSync.createdAppCreds, fcSync.deletedAppCredIDs)
	}

	// Drift via client_secret + name (matched by client_id), client_id (matched by auth_domain), and auth_domain (matched by name)
	driftCfg := &config.Config{
		ApplicationCredentials: []config.ApplicationCredentialConfig{
			{Domain: "home_connect", Name: "New Name", ClientID: "cid-1", ClientSecret: "new-secret"},
			{Domain: "spotify", ClientID: "cid-new", ClientSecret: "sp-sec", AuthDomain: "spotify_auth"},
			{Domain: "nest", Name: "Nest Cred", ClientID: "cid-nest", ClientSecret: "n-sec", AuthDomain: "nest_v2"},
		},
	}
	liveDrift := []ha.ApplicationCredential{
		{ID: "hc-1", Domain: "home_connect", Name: "Old Name", ClientID: "cid-1", ClientSecret: "old-secret"},
		{ID: "sp-1", Domain: "spotify", ClientID: "cid-old", ClientSecret: "sp-sec", AuthDomain: "spotify_auth"},
		{ID: "ne-1", Domain: "nest", Name: "Nest Cred", ClientID: "cid-nest", ClientSecret: "n-sec", AuthDomain: "nest_v1"},
	}

	// Dry-run drift does not mutate or leak secrets
	fcDriftDry := &fakeClient{appCreds: append([]ha.ApplicationCredential(nil), liveDrift...)}
	var outDrift bytes.Buffer
	sDriftDry, _ := syncer.New(fcDriftDry, driftCfg, syncer.WithDiff(true), syncer.WithOutput(&outDrift))
	if err := sDriftDry.Run(ctx); err != nil {
		t.Fatalf("drift dry-run failed: %v", err)
	}
	gotDrift := outDrift.String()
	if !strings.Contains(gotDrift, "client_secret") ||
		!strings.Contains(gotDrift, `name: "Old Name" -> "New Name"`) ||
		!strings.Contains(gotDrift, "client_id") ||
		!strings.Contains(gotDrift, `auth_domain: "nest_v1" -> "nest_v2"`) ||
		strings.Contains(gotDrift, "new-secret") ||
		strings.Contains(gotDrift, "old-secret") ||
		len(fcDriftDry.deletedAppCredIDs) != 0 {
		t.Fatalf("unexpected drift dry-run output=%q deleted=%v", gotDrift, fcDriftDry.deletedAppCredIDs)
	}

	// Update replaces drifted credentials (delete + create)
	fcDriftUpd := &fakeClient{appCreds: append([]ha.ApplicationCredential(nil), liveDrift...)}
	sDriftUpd, _ := syncer.New(fcDriftUpd, driftCfg, syncer.WithUpdate(true))
	if err := sDriftUpd.Run(ctx); err != nil {
		t.Fatalf("drift update failed: %v", err)
	}
	if len(fcDriftUpd.deletedAppCredIDs) != 3 || len(fcDriftUpd.createdAppCreds) != 3 || sDriftUpd.Counter("updated") != 3 {
		t.Fatalf("unexpected drift update deleted=%v created=%v updated=%d", fcDriftUpd.deletedAppCredIDs, fcDriftUpd.createdAppCreds, sDriftUpd.Counter("updated"))
	}

	// Error paths
	errCases := []struct {
		name string
		fc   *fakeClient
	}{
		{
			name: "list error",
			fc:   &fakeClient{listAppCredsErr: errors.New("list boom")},
		},
		{
			name: "create error",
			fc:   &fakeClient{createAppCredErr: errors.New("create boom")},
		},
		{
			name: "delete error on replace",
			fc: &fakeClient{
				appCreds:         []ha.ApplicationCredential{{ID: "hc-1", Domain: "home_connect", Name: "Home Assistant", ClientID: "cid-1", ClientSecret: "old"}},
				deleteAppCredErr: errors.New("in use"),
			},
		},
		{
			name: "recreate error on replace",
			fc: &fakeClient{
				appCreds:         []ha.ApplicationCredential{{ID: "hc-1", Domain: "home_connect", Name: "Home Assistant", ClientID: "cid-1", ClientSecret: "old"}},
				createAppCredErr: errors.New("recreate boom"),
			},
		},
	}
	for _, tc := range errCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s, _ := syncer.New(tc.fc, createCfg, syncer.WithUpdate(true))
			if err := s.Run(ctx); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}
}

func TestIntegrationRemoval(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	// Already absent -> no-op
	cfgAll := &config.Config{
		Integrations: []config.IntegrationConfig{{Domain: "smartthings", State: "absent"}},
	}
	fcEmpty := &fakeClient{}
	sEmpty, _ := syncer.New(fcEmpty, cfgAll, syncer.WithUpdate(true))
	if err := sEmpty.Run(ctx); err != nil || sEmpty.Counter("drift") != 0 || len(fcEmpty.deletedEntries) != 0 {
		t.Fatalf("already absent failed: drift=%d deleted=%v err=%v", sEmpty.Counter("drift"), fcEmpty.deletedEntries, err)
	}

	// Present, empty title removes all matching entries (dry-run then update)
	entries := []ha.ConfigEntry{
		{EntryID: "e1", Domain: "smartthings", Title: "My home", State: "setup_retry"},
		{EntryID: "e2", Domain: "smartthings", Title: "Cabin", State: "loaded"},
	}
	var out bytes.Buffer
	fcDry := &fakeClient{configEntries: entries}
	sDry, _ := syncer.New(fcDry, cfgAll, syncer.WithOutput(&out))
	if err := sDry.Run(ctx); err != nil || sDry.Counter("drift") != 2 || len(fcDry.deletedEntries) != 0 || !strings.Contains(out.String(), "- integration smartthings (My home) (e1)") {
		t.Fatalf("absent dry-run failed: drift=%d deleted=%v out=%q err=%v", sDry.Counter("drift"), fcDry.deletedEntries, out.String(), err)
	}

	fcUpd := &fakeClient{configEntries: entries}
	sUpd, _ := syncer.New(fcUpd, cfgAll, syncer.WithUpdate(true))
	if err := sUpd.Run(ctx); err != nil || sUpd.Counter("deleted") != 2 || len(fcUpd.deletedEntries) != 2 {
		t.Fatalf("absent update failed: deleted=%d ids=%v err=%v", sUpd.Counter("deleted"), fcUpd.deletedEntries, err)
	}

	// Specific title removes only matching title
	cfgByTitle := &config.Config{
		Integrations: []config.IntegrationConfig{{Domain: "smartthings", Title: "My home", State: "absent"}},
	}
	fcTitle := &fakeClient{configEntries: entries}
	sTitle, _ := syncer.New(fcTitle, cfgByTitle, syncer.WithUpdate(true))
	if err := sTitle.Run(ctx); err != nil || len(fcTitle.deletedEntries) != 1 || fcTitle.deletedEntries[0] != "e1" {
		t.Fatalf("absent by title failed: ids=%v err=%v", fcTitle.deletedEntries, err)
	}

	// Delete error propagates
	fcErr := &fakeClient{configEntries: entries[:1], deleteEntryErr: errors.New("delete boom")}
	sErr, _ := syncer.New(fcErr, cfgAll, syncer.WithUpdate(true))
	if err := sErr.Run(ctx); err == nil {
		t.Fatal("expected error from DeleteConfigEntry")
	}
}

func TestConfigFlowProgress(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	// Single-step flow returning progress -> progress_done -> create_entry
	cfgSingle := &config.Config{
		Integrations: []config.IntegrationConfig{{
			Domain: "localthings",
			Data:   map[string]any{"host": "192.168.80.66"},
		}},
	}
	fcSingle := &fakeClient{
		configFlow:       &ha.FlowResponse{FlowID: "f-lt", Type: "form", StepID: "user"},
		configSubmitResp: &ha.FlowResponse{FlowID: "f-lt", Type: "progress", StepID: "probing"},
		configGetQueue: []*ha.FlowResponse{
			{FlowID: "f-lt", Type: "progress", StepID: "probing"},
			{FlowID: "f-lt", Type: "progress_done", StepID: "probing"},
			{FlowID: "f-lt", Type: "create_entry"},
		},
	}
	sSingle, _ := syncer.New(
		fcSingle,
		cfgSingle,
		syncer.WithUpdate(true),
		syncer.WithFlowPollInterval(time.Millisecond),
		syncer.WithFlowPollTimeout(time.Second),
	)
	if err := sSingle.Run(ctx); err != nil || sSingle.Counter("created") != 1 {
		t.Fatalf("single-step progress flow failed: created=%d err=%v", sSingle.Counter("created"), err)
	}

	// Multi-step flow with progress step before final form
	cfgMulti := &config.Config{
		Integrations: []config.IntegrationConfig{{
			Domain: "localthings",
			Steps: map[string]map[string]any{
				"user":    {"host": "192.168.80.66"},
				"confirm": {},
			},
		}},
	}
	fcMulti := &fakeClient{
		configFlow: &ha.FlowResponse{FlowID: "f-multi", Type: "form", StepID: "user"},
		configSubmitQueue: []*ha.FlowResponse{
			{FlowID: "f-multi", Type: "progress", StepID: "probing"},
			{FlowID: "f-multi", Type: "create_entry"},
		},
		configGetQueue: []*ha.FlowResponse{
			{FlowID: "f-multi", Type: "form", StepID: "confirm"},
		},
	}
	sMulti, _ := syncer.New(fcMulti, cfgMulti, syncer.WithUpdate(true), syncer.WithFlowPollInterval(time.Millisecond))
	if err := sMulti.Run(ctx); err != nil || sMulti.Counter("created") != 1 {
		t.Fatalf("multi-step progress flow failed: created=%d err=%v", sMulti.Counter("created"), err)
	}

	// Reconfigure flow with progress step -> reconfigure_successful
	cfgRec := &config.Config{
		Integrations: []config.IntegrationConfig{{
			Domain:      "localthings",
			Title:       "Refrigerator",
			Reconfigure: true,
			Data:        map[string]any{"host": "192.168.80.66"},
		}},
	}
	fcRec := &fakeClient{
		configEntries:    []ha.ConfigEntry{{EntryID: "lt1", Domain: "localthings", Title: "Refrigerator", State: "setup_error"}},
		configFlow:       &ha.FlowResponse{FlowID: "f-rec", DataSchema: []ha.FlowField{{Name: "host", Default: "192.168.80.10"}}},
		configSubmitResp: &ha.FlowResponse{FlowID: "f-rec", Type: "progress", StepID: "probing"},
		configGetQueue: []*ha.FlowResponse{
			{FlowID: "f-rec", Type: "abort", Reason: "reconfigure_successful"},
		},
	}
	sRec, _ := syncer.New(fcRec, cfgRec, syncer.WithUpdate(true), syncer.WithFlowPollInterval(time.Millisecond))
	if err := sRec.Run(ctx); err != nil || sRec.Counter("updated") != 1 {
		t.Fatalf("reconfigure progress flow failed: updated=%d err=%v", sRec.Counter("updated"), err)
	}

	// Poll errors in single-step, multi-step, and reconfigure flows
	pollErr := errors.New("poll boom")
	for _, tc := range []struct {
		name string
		cfg  *config.Config
		fc   *fakeClient
	}{
		{
			name: "single-step poll error",
			cfg:  cfgSingle,
			fc: &fakeClient{
				configFlow:       &ha.FlowResponse{FlowID: "f-e1", Type: "form", StepID: "user"},
				configSubmitResp: &ha.FlowResponse{FlowID: "f-e1", Type: "progress", StepID: "probing"},
				getConfigFlowErr: pollErr,
			},
		},
		{
			name: "multi-step poll error",
			cfg:  cfgMulti,
			fc: &fakeClient{
				configFlow:       &ha.FlowResponse{FlowID: "f-e2", Type: "form", StepID: "user"},
				configSubmitResp: &ha.FlowResponse{FlowID: "f-e2", Type: "progress", StepID: "probing"},
				getConfigFlowErr: pollErr,
			},
		},
		{
			name: "reconfigure poll error",
			cfg:  cfgRec,
			fc: &fakeClient{
				configEntries:    []ha.ConfigEntry{{EntryID: "lt1", Domain: "localthings", Title: "Refrigerator", State: "setup_error"}},
				configFlow:       &ha.FlowResponse{FlowID: "f-e3", DataSchema: []ha.FlowField{{Name: "host", Default: "192.168.80.10"}}},
				configSubmitResp: &ha.FlowResponse{FlowID: "f-e3", Type: "progress", StepID: "probing"},
				getConfigFlowErr: pollErr,
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s, _ := syncer.New(tc.fc, tc.cfg, syncer.WithUpdate(true), syncer.WithFlowPollInterval(time.Millisecond))
			if err := s.Run(ctx); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}

	// Progress timeout aborts flow
	fcTimeout := &fakeClient{
		configFlow:       &ha.FlowResponse{FlowID: "f-to", Type: "form", StepID: "user"},
		configSubmitResp: &ha.FlowResponse{FlowID: "f-to", Type: "progress", StepID: "probing"},
		configGetResp:    &ha.FlowResponse{FlowID: "f-to", Type: "progress", StepID: "probing"},
	}
	sTimeout, _ := syncer.New(
		fcTimeout,
		cfgSingle,
		syncer.WithUpdate(true),
		syncer.WithFlowPollInterval(2*time.Millisecond),
		syncer.WithFlowPollTimeout(time.Millisecond),
	)
	if err := sTimeout.Run(ctx); err == nil || !strings.Contains(err.Error(), "timed out") || len(fcTimeout.abortedFlows) != 1 {
		t.Fatalf("expected progress timeout with abort: aborted=%v err=%v", fcTimeout.abortedFlows, err)
	}

	// Context cancelled while polling progress aborts flow
	cancelCtx, cancel := context.WithCancel(ctx)
	cancel()
	fcCancel := &fakeClient{
		configFlow:       &ha.FlowResponse{FlowID: "f-cc", Type: "form", StepID: "user"},
		configSubmitResp: &ha.FlowResponse{FlowID: "f-cc", Type: "progress", StepID: "probing"},
	}
	sCancel, _ := syncer.New(
		fcCancel,
		cfgSingle,
		syncer.WithUpdate(true),
		syncer.WithFlowPollInterval(time.Hour),
		syncer.WithFlowPollTimeout(time.Hour),
	)
	if err := sCancel.Run(cancelCtx); !errors.Is(err, context.Canceled) || len(fcCancel.abortedFlows) != 1 {
		t.Fatalf("expected context canceled with abort: aborted=%v err=%v", fcCancel.abortedFlows, err)
	}
}

func TestSyncerEnabled(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	cfg := &config.Config{
		Enabled: map[string]bool{ //nolint:nosetmap // boolean enabled state per entity_id, not a set
			"camera.already_on":  true,
			"camera.already_off": false,
			"camera.enable_me":   true,
			"camera.disable_me":  false,
			"camera.missing":     true,
		},
	}

	makeEntities := func() []ha.EntityEntry {
		return []ha.EntityEntry{
			{EntityID: "camera.already_on"},
			{EntityID: "camera.already_off", DisabledBy: new("integration")},
			{EntityID: "camera.enable_me", DisabledBy: new("integration")},
			{EntityID: "camera.disable_me"},
		}
	}

	// Dry-run: reports drift and missing entity warning without mutating.
	fcDry := &fakeClient{entities: makeEntities()}
	var dryOut bytes.Buffer
	drySum := runSummary(t)
	sDry, err := syncer.New(fcDry, cfg, syncer.WithOutput(&dryOut), syncer.WithSummary(drySum))
	if err != nil {
		t.Fatalf("syncer.New: %v", err)
	}
	if err := sDry.Run(ctx); err != nil {
		t.Fatalf("dry-run Run: %v", err)
	}
	if sDry.Counter("drift") != 2 || sDry.Counter("updated") != 0 || sDry.Counter("warnings") != 1 {
		t.Fatalf("unexpected dry-run counters: drift=%d updated=%d warnings=%d", sDry.Counter("drift"), sDry.Counter("updated"), sDry.Counter("warnings"))
	}
	if len(fcDry.entityDisabled) != 0 {
		t.Fatalf("expected no updates in dry-run, got %v", fcDry.entityDisabled)
	}
	if !strings.Contains(dryOut.String(), "~ enabled camera.enable_me: false -> true") ||
		!strings.Contains(dryOut.String(), "~ enabled camera.disable_me: true -> false") {
		t.Fatalf("unexpected dry-run diff:\n%s", dryOut.String())
	}

	// Update mode: enables integration-disabled entity (nil) and disables enabled entity ("user").
	fcUpd := &fakeClient{entities: makeEntities()}
	sUpd, _ := syncer.New(fcUpd, cfg, syncer.WithUpdate(true))
	if err := sUpd.Run(ctx); err != nil {
		t.Fatalf("update Run: %v", err)
	}
	if sUpd.Counter("updated") != 2 || len(fcUpd.entityDisabled) != 2 {
		t.Fatalf("expected 2 updates, got counter=%d map=%v", sUpd.Counter("updated"), fcUpd.entityDisabled)
	}
	if got, ok := fcUpd.entityDisabled["camera.enable_me"]; !ok || got != nil {
		t.Fatalf("expected nil disabled_by for camera.enable_me, got ok=%t val=%v", ok, got)
	}
	if got, ok := fcUpd.entityDisabled["camera.disable_me"]; !ok || got == nil || *got != "user" {
		t.Fatalf("expected \"user\" disabled_by for camera.disable_me, got ok=%t val=%v", ok, got)
	}

	// Strict mode fails on missing entity.
	fcStrict := &fakeClient{entities: makeEntities()}
	sStrict, _ := syncer.New(fcStrict, cfg, syncer.WithStrict(true))
	if err := sStrict.Run(ctx); err == nil || !strings.Contains(err.Error(), "camera.missing") {
		t.Fatalf("expected strict missing entity error, got %v", err)
	}

	// Client update error propagates.
	fcErr := &fakeClient{
		entities:    makeEntities(),
		disabledErr: errors.New("ws boom"),
	}
	sErr, _ := syncer.New(fcErr, &config.Config{
		Enabled: map[string]bool{"camera.enable_me": true}, //nolint:nosetmap // boolean enabled state per entity_id, not a set
	}, syncer.WithUpdate(true))
	if err := sErr.Run(ctx); err == nil || !strings.Contains(err.Error(), "ws boom") {
		t.Fatalf("expected update error, got %v", err)
	}
}
