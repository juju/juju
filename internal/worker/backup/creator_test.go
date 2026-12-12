// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package backup

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	stdtesting "testing"

	"github.com/canonical/gomock/gomock"
	"github.com/juju/clock"
	"github.com/juju/names/v6"
	"github.com/juju/tc"
	"gopkg.in/yaml.v3"

	"github.com/juju/juju/core/arch"
	corebackups "github.com/juju/juju/core/backups"
	corebase "github.com/juju/juju/core/base"
	"github.com/juju/juju/core/database"
	"github.com/juju/juju/core/instance"
	"github.com/juju/juju/core/machine"
	coremodel "github.com/juju/juju/core/model"
	"github.com/juju/juju/core/objectstore"
	controllernodeerrors "github.com/juju/juju/domain/controllernode/errors"
	domainexport "github.com/juju/juju/domain/export"
	controllertypes "github.com/juju/juju/domain/export/types/controller/v4_2_0"
	modeltypes "github.com/juju/juju/domain/export/types/v4_2_0"
	environsconfig "github.com/juju/juju/environs/config"
	loggertesting "github.com/juju/juju/internal/logger/testing"
	objectstoreerrors "github.com/juju/juju/internal/objectstore/errors"
	"github.com/juju/juju/internal/recovery"
	"github.com/juju/juju/internal/testhelpers"
	"github.com/juju/juju/internal/uuid"
)

type backupsSuite struct {
	testhelpers.IsolationSuite

	controllerUUID      string
	controllerModelUUID coremodel.UUID
	modelUUID           string
	dataDirPath         string
	agentDataDirPath    string
	logDirPath          string

	controllerExport *MockControllerExportService
	modelConfig      *MockModelConfigService
	controller       *MockControllerModelLister
	controllerNodes  *MockControllerNodeLister
	modelServices    *MockModelExportDomainServices
	modelExport      *MockModelExportService
	machineService   *MockMachineService

	// Object stores the creator streams referenced objects from. The
	// default empty stores satisfy models whose exports reference no
	// objects; tests override them per case.
	controllerStore *stubObjectStore
	modelStore      *stubObjectStore

	// Captured by the patched core archive creation.
	archiveData  []byte
	createdMeta  *corebackups.Metadata
	createdArgs  corebackups.CreateArgs
	createdDumps []string
}

func TestBackupsSuite(t *stdtesting.T) {
	tc.Run(t, &backupsSuite{})
}

func (s *backupsSuite) SetUpTest(c *tc.C) {
	s.IsolationSuite.SetUpTest(c)

	s.controllerUUID = uuid.MustNewUUID().String()
	s.controllerModelUUID = coremodel.UUID(uuid.MustNewUUID().String())
	s.modelUUID = uuid.MustNewUUID().String()
	// The paths are only assembled into corebackups.Paths: the file
	// walk is patched, so nothing reads them. Real empty directories
	// make any accidental real walk fail loudly.
	s.dataDirPath = c.MkDir()
	s.agentDataDirPath = c.MkDir()
	s.logDirPath = c.MkDir()

	s.controllerStore = &stubObjectStore{objects: map[string][]byte{}}
	s.modelStore = &stubObjectStore{objects: map[string][]byte{}}
}

// setupMocks creates mocks for the archive creator services.
func (s *backupsSuite) setupMocks(c *tc.C) *gomock.Controller {
	ctrl := gomock.NewController(c)

	s.controllerExport = NewMockControllerExportService(ctrl)
	s.modelConfig = NewMockModelConfigService(ctrl)
	s.controller = NewMockControllerModelLister(ctrl)
	s.controllerNodes = NewMockControllerNodeLister(ctrl)
	s.modelServices = NewMockModelExportDomainServices(ctrl)
	s.modelExport = NewMockModelExportService(ctrl)
	s.machineService = NewMockMachineService(ctrl)

	// Machine-controller metadata resolves the controller machine's cloud
	// instance ID through the machine service. Failure-path tests may not
	// reach metadata assembly, so allow zero calls here.
	s.machineService.EXPECT().GetMachineUUID(gomock.Any(), machine.Name("0")).Return(machine.UUID("controller-machine-uuid"), nil).AnyTimes()
	s.machineService.EXPECT().GetInstanceID(gomock.Any(), machine.UUID("controller-machine-uuid")).Return(instance.Id("inst-controller-0"), nil).AnyTimes()
	s.machineService.EXPECT().GetMachineBase(gomock.Any(), machine.Name("0")).Return(corebase.MustParseBaseFromString("ubuntu@24.04"), nil).AnyTimes()

	c.Cleanup(func() {
		s.controllerExport = nil
		s.modelConfig = nil
		s.controller = nil
		s.controllerNodes = nil
		s.modelServices = nil
		s.modelExport = nil
		s.machineService = nil
	})

	return ctrl
}

// newCreatorConfig returns a CreatorConfig wired to the suite's mocked
// dependencies and the given model services resolver.
func (s *backupsSuite) newCreatorConfig(c *tc.C, modelServicesFor ModelServicesGetterFunc) CreatorConfig {
	return CreatorConfig{
		MachineTag:                    names.NewMachineTag("0"),
		ControllerUUID:                s.controllerUUID,
		ControllerModelUUID:           s.controllerModelUUID,
		DataDir:                       s.dataDirPath,
		AgentDataDir:                  s.agentDataDirPath,
		LogDir:                        s.logDirPath,
		MachineInstanceIDGetter:       MachineInstanceID,
		MachineBaseGetter:             MachineBase,
		ControllerExport:              s.controllerExport,
		ModelServicesGetter:           modelServicesFor,
		ControllerModelMachineService: s.machineService,
		ModelConfig:                   s.modelConfig,
		ControllerModelLister:         s.controller,
		ControllerNodes:               s.controllerNodes,
		ControllerObjectStore:         s.controllerStore,
		ObjectStoreForModel: ObjectStoreForModelFunc(func(context.Context, string) (ReadObjectStore, error) {
			return s.modelStore, nil
		}),
		Clock:  clock.WallClock,
		Logger: loggertesting.WrapCheckLog(c),
	}
}

// newCreatorFromConfig returns a Creator wired to the given config.
func (s *backupsSuite) newCreatorFromConfig(c *tc.C, cfg CreatorConfig) *Creator {
	creator, err := NewCreator(cfg)
	c.Assert(err, tc.ErrorIsNil)
	return creator
}

// newCreator returns a Creator wired to the suite's mocked dependencies
// and the given model services resolver.
func (s *backupsSuite) newCreator(c *tc.C, modelServicesFor ModelServicesGetterFunc) *Creator {
	return s.newCreatorFromConfig(c, s.newCreatorConfig(c, modelServicesFor))
}

func (s *backupsSuite) TestCreatorConfigValidate(c *tc.C) {
	defer s.setupMocks(c).Finish()

	config := CreatorConfig{
		MachineTag:                    names.NewMachineTag("0"),
		ControllerUUID:                s.controllerUUID,
		ControllerModelUUID:           s.controllerModelUUID,
		DataDir:                       s.dataDirPath,
		AgentDataDir:                  s.agentDataDirPath,
		LogDir:                        s.logDirPath,
		MachineInstanceIDGetter:       MachineInstanceID,
		MachineBaseGetter:             MachineBase,
		ControllerExport:              s.controllerExport,
		ModelServicesGetter:           s.modelServicesFor(),
		ControllerModelMachineService: s.machineService,
		ModelConfig:                   s.modelConfig,
		ControllerModelLister:         s.controller,
		ControllerNodes:               s.controllerNodes,
		ControllerObjectStore:         s.controllerStore,
		ObjectStoreForModel: ObjectStoreForModelFunc(func(context.Context, string) (ReadObjectStore, error) {
			return s.modelStore, nil
		}),
		Clock:  clock.WallClock,
		Logger: loggertesting.WrapCheckLog(c),
	}
	tests := []struct {
		change  func(*CreatorConfig)
		message string
	}{
		{func(c *CreatorConfig) { c.MachineTag = nil }, "nil MachineTag not valid"},
		{func(c *CreatorConfig) { c.ControllerUUID = "" }, "empty ControllerUUID not valid"},
		{func(c *CreatorConfig) { c.ControllerModelUUID = "bad" }, "controller model UUID: .*"},
		{func(c *CreatorConfig) { c.DataDir = "" }, "empty DataDir not valid"},
		{func(c *CreatorConfig) { c.AgentDataDir = "" }, "empty AgentDataDir not valid"},
		{func(c *CreatorConfig) { c.LogDir = "" }, "empty LogDir not valid"},
		{func(c *CreatorConfig) { c.MachineInstanceIDGetter = nil }, "nil MachineInstanceIDGetter not valid"},
		{func(c *CreatorConfig) { c.MachineBaseGetter = nil }, "nil MachineBaseGetter not valid"},
		{func(c *CreatorConfig) { c.ControllerExport = nil }, "nil ControllerExport not valid"},
		{func(c *CreatorConfig) { c.ModelServicesGetter = nil }, "nil ModelServicesGetter not valid"},
		{func(c *CreatorConfig) { c.ControllerModelMachineService = nil }, "nil ControllerModelMachineService not valid"},
		{func(c *CreatorConfig) { c.ModelConfig = nil }, "nil ModelConfig not valid"},
		{func(c *CreatorConfig) { c.ControllerModelLister = nil }, "nil ControllerModelLister not valid"},
		{func(c *CreatorConfig) { c.ControllerNodes = nil }, "nil ControllerNodes not valid"},
		{func(c *CreatorConfig) { c.ControllerObjectStore = nil }, "nil ControllerObjectStore not valid"},
		{func(c *CreatorConfig) { c.ObjectStoreForModel = nil }, "nil ObjectStoreForModel not valid"},
		{func(c *CreatorConfig) { c.Clock = nil }, "nil Clock not valid"},
		{func(c *CreatorConfig) { c.Logger = nil }, "nil Logger not valid"},
	}
	for _, test := range tests {
		cfg := config
		test.change(&cfg)
		err := cfg.Validate()
		c.Check(err, tc.ErrorMatches, test.message)
	}
}

// modelServicesFor returns a ModelServicesGetterFunc handing back the
// suite's model export services mock for every model UUID.
func (s *backupsSuite) modelServicesFor() ModelServicesGetterFunc {
	return ModelServicesGetterFunc(func(context.Context, coremodel.UUID) (ModelExportDomainServices, error) {
		return s.modelServices, nil
	})
}

// expectModelConfig primes the model config mock to resolve the backup
// directory to backupDir.
func (s *backupsSuite) expectModelConfig(c *tc.C, backupDir string) {
	cfg, err := environsconfig.New(environsconfig.UseDefaults, map[string]any{
		"backup-dir": backupDir,
		"uuid":       s.controllerModelUUID.String(),
		"type":       "manual",
		"name":       "controller",
	})
	c.Assert(err, tc.ErrorIsNil)
	s.modelConfig.EXPECT().ModelConfig(gomock.Any()).Return(cfg, nil)
}

// expectControllerExport primes the controller node lister to report the
// given controller machines (defaulting to two), and the controller export
// mock to return an export stamped with the latest controller export
// version.
func (s *backupsSuite) expectControllerExport(controllerIDs ...string) {
	if len(controllerIDs) == 0 {
		controllerIDs = []string{"0", "1"}
	}
	s.controllerNodes.EXPECT().GetControllerIDs(gomock.Any()).Return(controllerIDs, nil)
	s.controllerExport.EXPECT().Export(gomock.Any()).Return(&domainexport.ControllerExport{
		Version: domainexport.LatestControllerExportVersion(),
		Payload: &controllertypes.ControllerExport{},
	}, nil)
}

// expectFilesToBackUp patches the core file collection to return one
// file, asserting the paths the creator assembled from its fields and
// the model config.
func (s *backupsSuite) expectFilesToBackUp(c *tc.C, backupDir string) []string {
	blob := filepath.Join(c.MkDir(), "blob")
	c.Assert(os.WriteFile(blob, []byte("blob"), 0644), tc.ErrorIsNil)

	s.PatchValue(&corebackups.GetFilesToBackUp, func(rootDir string, paths *corebackups.Paths) ([]string, error) {
		c.Check(rootDir, tc.Equals, "")
		c.Check(*paths, tc.DeepEquals, corebackups.Paths{
			BackupDir:    backupDir,
			DataDir:      s.dataDirPath,
			AgentDataDir: s.agentDataDirPath,
			LogsDir:      s.logDirPath,
		})
		return []string{blob}, nil
	})
	return []string{blob}
}

// expectArchiveCreation patches the core archive creation to capture the
// metadata and arguments the creator assembled, reading the staged dumps
// while their readers are still open. The stub writes the archive into
// the destination directory it is given, so the creator's temporary
// workspace semantics are exercised for real.
func (s *backupsSuite) expectArchiveCreation(c *tc.C, backupDir string) {
	s.archiveData = []byte("test archive data")
	s.PatchValue(&corebackups.Create, func(_ context.Context, meta *corebackups.Metadata, args corebackups.CreateArgs) (string, error) {
		s.createdMeta = meta
		s.createdArgs = args
		s.createdDumps = nil
		for _, entry := range args.DumpEntries {
			data, err := io.ReadAll(entry.Reader)
			c.Assert(err, tc.ErrorIsNil)
			s.createdDumps = append(s.createdDumps, string(data))
		}
		// The archive must land in a per-request temporary directory
		// under the backup dir, never in the backup dir itself.
		c.Check(args.DestinationDir, tc.Not(tc.Equals), backupDir)
		c.Check(strings.HasPrefix(args.DestinationDir, backupDir), tc.IsTrue)
		filename := filepath.Join(args.DestinationDir, "juju-backup-test.tar.gz")
		err := os.WriteFile(filename, s.archiveData, 0600)
		c.Assert(err, tc.ErrorIsNil)
		return filename, nil
	})
}

// assertNoArchive verifies that Create left no archive or staged dumps
// behind in backupDir.
func (s *backupsSuite) assertNoArchive(c *tc.C, backupDir string) {
	entries, err := os.ReadDir(backupDir)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(entries, tc.HasLen, 0)
}

func (s *backupsSuite) TestCreate(c *tc.C) {
	defer s.setupMocks(c).Finish()

	backupDir := c.MkDir()
	files := s.expectFilesToBackUp(c, backupDir)
	s.expectArchiveCreation(c, backupDir)
	s.expectModelConfig(c, backupDir)
	s.expectControllerExport()
	s.controller.EXPECT().GetModelNamespaces(gomock.Any()).Return([]string{s.modelUUID}, nil)
	s.modelServices.EXPECT().Export().Return(s.modelExport)
	s.modelExport.EXPECT().Export(gomock.Any()).Return(&domainexport.ModelExport{
		Version: domainexport.LatestSupportedPayloadVersion(),
		Payload: &modeltypes.ModelExport{},
	}, nil)

	meta, archivePath, cleanup, err := s.newCreator(c, s.modelServicesFor()).Create(c.Context(), "test")
	c.Assert(err, tc.ErrorIsNil)

	c.Check(meta.Notes, tc.Equals, "test")
	c.Check(meta.FormatVersion, tc.Equals, int64(2))
	c.Check(meta.Controller.HANodes, tc.Equals, int64(2))

	// The archive sits in the creator's temporary workspace until the
	// caller cleans up.
	staged, err := os.ReadFile(archivePath)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(staged, tc.DeepEquals, s.archiveData)

	// The metadata is assembled from the request and the services.
	c.Check(s.createdMeta.Notes, tc.Equals, "test")
	c.Check(s.createdMeta.Origin.Model, tc.Equals, s.controllerModelUUID.String())
	c.Check(s.createdMeta.Origin.Machine, tc.Equals, "0")
	c.Check(s.createdMeta.Origin.Base, tc.Equals, "ubuntu@24.04/stable")
	c.Check(s.createdMeta.Origin.Arch, tc.Equals, arch.HostArch())
	c.Check(s.createdMeta.Controller.UUID, tc.Equals, s.controllerUUID)
	c.Check(s.createdMeta.Controller.MachineID, tc.Equals, "0")
	c.Check(s.createdMeta.Controller.MachineInstanceID, tc.Equals, "inst-controller-0")
	c.Check(s.createdMeta.Controller.HANodes, tc.Equals, int64(2))

	// The archive is created with the collected files and one dump per
	// database: the controller's plus one per registered model
	// namespace.
	c.Check(s.createdArgs.FilesToBackUp, tc.DeepEquals, files)
	c.Check(s.createdArgs.Clock, tc.NotNil)

	c.Assert(s.createdArgs.DumpEntries, tc.HasLen, 2)
	c.Check(s.createdArgs.DumpEntries[0].Name, tc.Equals, "controller.yaml")
	c.Check(s.createdArgs.DumpEntries[1].Name, tc.Equals, "models/"+s.modelUUID+".yaml")

	// The staged dumps carry the exports the services returned.
	var controllerEnvelope domainexport.ControllerExport
	err = yaml.Unmarshal([]byte(s.createdDumps[0]), &controllerEnvelope)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(controllerEnvelope.Version, tc.Equals, domainexport.LatestControllerExportVersion())

	var modelEnvelope domainexport.ModelExport
	err = yaml.Unmarshal([]byte(s.createdDumps[1]), &modelEnvelope)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(modelEnvelope.Version, tc.Equals, domainexport.LatestSupportedPayloadVersion())

	// Cleanup removes the temporary workspace with the archive in it.
	cleanup()
	s.assertNoArchive(c, backupDir)
}

// TestCreateWithObjects verifies that every object referenced by the
// exports is streamed into the archive through its namespace's object
// store: the controller namespace for controller objects, the model
// UUID for model objects. This is what makes archives from S3-backed
// controllers self-contained: the blobs never touch the local
// filesystem of the controller machine.
func (s *backupsSuite) TestCreateWithObjects(c *tc.C) {
	defer s.setupMocks(c).Finish()

	controllerBlob := []byte("controller blob content")
	modelBlob := []byte("model blob content")
	controllerSHA256 := sha256.Sum256(controllerBlob)
	controllerSHA384 := sha512.Sum384(controllerBlob)
	modelSHA256 := sha256.Sum256(modelBlob)
	modelSHA384 := sha512.Sum384(modelBlob)
	controllerSHA256Hex := hex.EncodeToString(controllerSHA256[:])
	controllerSHA384Hex := hex.EncodeToString(controllerSHA384[:])
	modelSHA256Hex := hex.EncodeToString(modelSHA256[:])
	modelSHA384Hex := hex.EncodeToString(modelSHA384[:])

	s.controllerStore.objects[controllerSHA256Hex] = controllerBlob
	s.modelStore.objects[modelSHA256Hex] = modelBlob

	backupDir := c.MkDir()
	s.expectFilesToBackUp(c, backupDir)
	s.expectArchiveCreation(c, backupDir)
	s.expectModelConfig(c, backupDir)
	s.controllerNodes.EXPECT().GetControllerIDs(gomock.Any()).Return([]string{"0"}, nil)
	s.controllerExport.EXPECT().Export(gomock.Any()).Return(&domainexport.ControllerExport{
		Version: domainexport.LatestControllerExportVersion(),
		Payload: &controllertypes.ControllerExport{
			ObjectStoreMetadata: []controllertypes.ObjectStoreMetadata{{
				UUID:   uuid.MustNewUUID().String(),
				Sha256: controllerSHA256Hex,
				Sha384: controllerSHA384Hex,
				Size:   int64(len(controllerBlob)),
			}},
		},
	}, nil)
	s.controller.EXPECT().GetModelNamespaces(gomock.Any()).Return([]string{s.modelUUID}, nil)
	s.modelServices.EXPECT().Export().Return(s.modelExport)
	s.modelExport.EXPECT().Export(gomock.Any()).Return(&domainexport.ModelExport{
		Version: domainexport.LatestSupportedPayloadVersion(),
		Payload: &modeltypes.ModelExport{
			ObjectStoreMetadata: []modeltypes.ObjectStoreMetadata{{
				UUID:   uuid.MustNewUUID().String(),
				Sha256: modelSHA256Hex,
				Sha384: modelSHA384Hex,
				Size:   int64(len(modelBlob)),
			}},
		},
	}, nil)

	_, _, cleanup, err := s.newCreator(c, s.modelServicesFor()).Create(c.Context(), "")
	c.Assert(err, tc.ErrorIsNil)
	defer cleanup()

	// One object entry per inventoried object, in the data directory
	// layout restore expects.
	c.Assert(s.createdArgs.ObjectEntries, tc.HasLen, 2)
	c.Check(s.createdArgs.DataDir, tc.Equals, s.dataDirPath)

	byNamespace := map[string]corebackups.ObjectEntry{}
	for _, entry := range s.createdArgs.ObjectEntries {
		byNamespace[entry.Namespace] = entry
	}

	controllerEntry, ok := byNamespace[database.ControllerNS]
	c.Assert(ok, tc.IsTrue)
	c.Check(controllerEntry.SHA256, tc.Equals, controllerSHA256Hex)
	c.Check(controllerEntry.SHA384, tc.Equals, controllerSHA384Hex)
	c.Check(controllerEntry.Size, tc.Equals, int64(len(controllerBlob)))

	modelEntry, ok := byNamespace[s.modelUUID]
	c.Assert(ok, tc.IsTrue)
	c.Check(modelEntry.SHA256, tc.Equals, modelSHA256Hex)
	c.Check(modelEntry.SHA384, tc.Equals, modelSHA384Hex)

	// Each source streams its object from the namespace's object
	// store, identified by the exported full SHA-256.
	rc, err := controllerEntry.Source(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	content, err := io.ReadAll(rc)
	c.Assert(err, tc.ErrorIsNil)
	_ = rc.Close()
	c.Check(string(content), tc.Equals, string(controllerBlob))

	rc, err = modelEntry.Source(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	content, err = io.ReadAll(rc)
	c.Assert(err, tc.ErrorIsNil)
	_ = rc.Close()
	c.Check(string(content), tc.Equals, string(modelBlob))
}

// TestCreateGetFilesFailure verifies that a failure collecting the files
// to back up aborts Create and leaves no archive behind.
func (s *backupsSuite) TestCreateGetFilesFailure(c *tc.C) {
	defer s.setupMocks(c).Finish()

	backupDir := c.MkDir()
	boom := errors.New("cannot list files")

	s.expectModelConfig(c, backupDir)
	s.PatchValue(&corebackups.GetFilesToBackUp, func(string, *corebackups.Paths) ([]string, error) {
		return nil, boom
	})

	_, _, _, err := s.newCreator(c, s.modelServicesFor()).Create(c.Context(), "")
	c.Assert(err, tc.ErrorIs, boom)

	s.assertNoArchive(c, backupDir)
}

// TestCreateModelServicesFailure verifies that a failure resolving a model's
// export services aborts Create and leaves no archive behind.
func (s *backupsSuite) TestCreateModelServicesFailure(c *tc.C) {
	defer s.setupMocks(c).Finish()

	backupDir := c.MkDir()
	boom := errors.New("model services unavailable")
	modelServicesFor := ModelServicesGetterFunc(func(context.Context, coremodel.UUID) (ModelExportDomainServices, error) {
		return nil, boom
	})

	s.expectFilesToBackUp(c, backupDir)
	s.expectModelConfig(c, backupDir)
	s.expectControllerExport()
	s.controller.EXPECT().GetModelNamespaces(gomock.Any()).Return([]string{s.modelUUID}, nil)

	_, _, _, err := s.newCreator(c, modelServicesFor).Create(c.Context(), "")
	c.Assert(err, tc.ErrorIs, boom)

	s.assertNoArchive(c, backupDir)
}

// TestCreateModelNamespacesFailure verifies that a failure listing the
// registered model namespaces aborts Create and leaves no archive behind.
func (s *backupsSuite) TestCreateModelNamespacesFailure(c *tc.C) {
	defer s.setupMocks(c).Finish()

	backupDir := c.MkDir()
	boom := errors.New("cannot list models")

	s.expectFilesToBackUp(c, backupDir)
	s.expectModelConfig(c, backupDir)
	s.expectControllerExport()
	s.controller.EXPECT().GetModelNamespaces(gomock.Any()).Return(nil, boom)

	_, _, _, err := s.newCreator(c, s.modelServicesFor()).Create(c.Context(), "")
	c.Assert(err, tc.ErrorIs, boom)

	s.assertNoArchive(c, backupDir)
}

// TestCreateModelExportFailure verifies that a failure exporting a model's
// database aborts Create and leaves no archive behind.
func (s *backupsSuite) TestCreateModelExportFailure(c *tc.C) {
	defer s.setupMocks(c).Finish()

	backupDir := c.MkDir()
	boom := errors.New("cannot export model")

	s.expectFilesToBackUp(c, backupDir)
	s.expectModelConfig(c, backupDir)
	s.expectControllerExport()
	s.controller.EXPECT().GetModelNamespaces(gomock.Any()).Return([]string{s.modelUUID}, nil)
	s.modelServices.EXPECT().Export().Return(s.modelExport)
	s.modelExport.EXPECT().Export(gomock.Any()).Return(nil, boom)

	_, _, _, err := s.newCreator(c, s.modelServicesFor()).Create(c.Context(), "")
	c.Assert(err, tc.ErrorIs, boom)

	s.assertNoArchive(c, backupDir)
}

// TestCreateContextCancelled verifies that a cancelled context aborts
// Create between model exports, leaving no archive behind.
func (s *backupsSuite) TestCreateContextCancelled(c *tc.C) {
	defer s.setupMocks(c).Finish()

	backupDir := c.MkDir()
	ctx, cancel := context.WithCancel(c.Context())
	cancel()

	s.expectFilesToBackUp(c, backupDir)
	s.expectModelConfig(c, backupDir)
	s.expectControllerExport()
	s.controller.EXPECT().GetModelNamespaces(gomock.Any()).Return([]string{s.modelUUID}, nil)

	_, _, _, err := s.newCreator(c, s.modelServicesFor()).Create(ctx, "")
	c.Assert(err, tc.ErrorIs, context.Canceled)

	// No model export runs after cancellation.
	s.assertNoArchive(c, backupDir)
}

// TestCreateStageDumpsFailure verifies that a failure staging the
// database dumps aborts Create and leaves no archive behind. Staging
// happens in the backup directory, so a backup dir that is a regular
// file makes it fail regardless of privileges.
func (s *backupsSuite) TestCreateStageDumpsFailure(c *tc.C) {
	defer s.setupMocks(c).Finish()

	backupDir := filepath.Join(c.MkDir(), "backup-dir")
	c.Assert(os.WriteFile(backupDir, nil, 0644), tc.ErrorIsNil)

	s.expectFilesToBackUp(c, backupDir)
	s.expectModelConfig(c, backupDir)
	s.expectControllerExport()
	s.controller.EXPECT().GetModelNamespaces(gomock.Any()).Return([]string{s.modelUUID}, nil)
	s.modelServices.EXPECT().Export().Return(s.modelExport)
	s.modelExport.EXPECT().Export(gomock.Any()).Return(&domainexport.ModelExport{
		Payload: &modeltypes.ModelExport{},
	}, nil)
	s.PatchValue(&corebackups.Create, func(context.Context, *corebackups.Metadata, corebackups.CreateArgs) (string, error) {
		return "", errors.New("archive must not be created")
	})

	_, _, _, err := s.newCreator(c, s.modelServicesFor()).Create(c.Context(), "")
	c.Assert(err, tc.ErrorMatches, ".*not a directory")
}

func (s *backupsSuite) TestCreateOversizedDumpCleansUpStaging(c *tc.C) {
	defer s.setupMocks(c).Finish()

	backupDir := c.MkDir()
	s.expectFilesToBackUp(c, backupDir)
	s.expectModelConfig(c, backupDir)
	s.expectControllerExport()
	s.controller.EXPECT().GetModelNamespaces(gomock.Any()).Return([]string{s.modelUUID}, nil)
	s.modelServices.EXPECT().Export().Return(s.modelExport)
	s.modelExport.EXPECT().Export(gomock.Any()).Return(&domainexport.ModelExport{
		Payload: &modeltypes.ModelExport{},
	}, nil)

	// Extend the staged controller dump sparsely once staging completes,
	// exercising the size check without exporting or allocating a
	// gigabyte of test data.
	stageDumps := corebackups.StageDumps
	s.PatchValue(&corebackups.StageDumps, func(ctx context.Context, dir string, dumps []corebackups.NamedDump) (*corebackups.DumpStaging, error) {
		staging, err := stageDumps(ctx, dir, dumps)
		if err != nil {
			return nil, err
		}
		files, err := filepath.Glob(filepath.Join(dir, "juju-backup-dump-*", "controller.yaml"))
		c.Assert(err, tc.ErrorIsNil)
		c.Assert(files, tc.HasLen, 1)
		c.Assert(os.Truncate(files[0], recovery.MaxDumpSize+1), tc.ErrorIsNil)
		return staging, nil
	})

	_, _, _, err := s.newCreator(c, s.modelServicesFor()).Create(c.Context(), "")
	c.Check(err, tc.ErrorMatches, `database dump "controller.yaml" is .* bytes, exceeding .* recovery limit:.*`)
	s.assertNoArchive(c, backupDir)
}

// TestCreateNoModels verifies that a controller with no model namespaces
// still produces an archive containing only the controller dump.
func (s *backupsSuite) TestCreateNoModels(c *tc.C) {
	defer s.setupMocks(c).Finish()

	backupDir := c.MkDir()

	s.expectFilesToBackUp(c, backupDir)
	s.expectArchiveCreation(c, backupDir)
	s.expectModelConfig(c, backupDir)
	s.expectControllerExport()
	s.controller.EXPECT().GetModelNamespaces(gomock.Any()).Return([]string{}, nil)

	_, archivePath, cleanup, err := s.newCreator(c, s.modelServicesFor()).Create(c.Context(), "")
	c.Assert(err, tc.ErrorIsNil)

	c.Assert(s.createdArgs.DumpEntries, tc.HasLen, 1)
	c.Check(s.createdArgs.DumpEntries[0].Name, tc.Equals, "controller.yaml")

	_, err = os.Stat(archivePath)
	c.Assert(err, tc.ErrorIsNil)
	cleanup()
	s.assertNoArchive(c, backupDir)
}

// TestCreateControllerExportFailure verifies that a failure exporting the
// controller database aborts Create and leaves no archive behind.
func (s *backupsSuite) TestCreateControllerExportFailure(c *tc.C) {
	defer s.setupMocks(c).Finish()

	backupDir := c.MkDir()
	boom := errors.New("cannot export controller")

	s.expectFilesToBackUp(c, backupDir)
	s.expectModelConfig(c, backupDir)
	s.controllerNodes.EXPECT().GetControllerIDs(gomock.Any()).Return([]string{"0"}, nil)
	s.controllerExport.EXPECT().Export(gomock.Any()).Return(nil, boom)

	_, _, _, err := s.newCreator(c, s.modelServicesFor()).Create(c.Context(), "")
	c.Assert(err, tc.ErrorIs, boom)

	s.assertNoArchive(c, backupDir)
}

// TestCreateModelConfigFailure verifies that a failure reading the model
// config aborts Create and leaves no archive behind.
func (s *backupsSuite) TestCreateModelConfigFailure(c *tc.C) {
	defer s.setupMocks(c).Finish()

	backupDir := c.MkDir()
	boom := errors.New("cannot read model config")

	s.modelConfig.EXPECT().ModelConfig(gomock.Any()).Return(nil, boom)

	_, _, _, err := s.newCreator(c, s.modelServicesFor()).Create(c.Context(), "")
	c.Assert(err, tc.ErrorIs, boom)

	s.assertNoArchive(c, backupDir)
}

// TestCreateControllerNodesFailure verifies that a failure listing
// controller machine IDs aborts Create before any archive is created.
func (s *backupsSuite) TestCreateControllerNodesFailure(c *tc.C) {
	defer s.setupMocks(c).Finish()

	backupDir := c.MkDir()

	s.expectFilesToBackUp(c, backupDir)
	s.expectModelConfig(c, backupDir)
	s.controllerNodes.EXPECT().GetControllerIDs(gomock.Any()).Return(nil, controllernodeerrors.EmptyControllerIDs)

	_, _, _, err := s.newCreator(c, s.modelServicesFor()).Create(c.Context(), "")
	c.Assert(err, tc.ErrorIs, controllernodeerrors.EmptyControllerIDs)

	s.assertNoArchive(c, backupDir)
}

// TestCreateNoSpaceFailure verifies that insufficient disk space aborts
// Create and cleans up the staged dumps.
func (s *backupsSuite) TestCreateNoSpaceFailure(c *tc.C) {
	defer s.setupMocks(c).Finish()

	backupDir := c.MkDir()
	boom := errors.New("insufficient disk space")

	s.expectFilesToBackUp(c, backupDir)
	s.expectModelConfig(c, backupDir)
	s.expectControllerExport()
	s.controller.EXPECT().GetModelNamespaces(gomock.Any()).Return([]string{}, nil)
	s.PatchValue(&corebackups.CheckSpaceFor, func(string, int64) error {
		return boom
	})

	_, _, _, err := s.newCreator(c, s.modelServicesFor()).Create(c.Context(), "")
	c.Assert(err, tc.ErrorIs, boom)

	s.assertNoArchive(c, backupDir)
}

// TestCreateMissingBackupFile verifies that a file vanishing between
// collection and sizing is excluded from the space estimate without
// aborting Create.
func (s *backupsSuite) TestCreateMissingBackupFile(c *tc.C) {
	defer s.setupMocks(c).Finish()

	backupDir := c.MkDir()
	s.expectArchiveCreation(c, backupDir)
	s.expectModelConfig(c, backupDir)
	s.expectControllerExport()
	s.controller.EXPECT().GetModelNamespaces(gomock.Any()).Return([]string{}, nil)
	s.PatchValue(&corebackups.GetFilesToBackUp, func(string, *corebackups.Paths) ([]string, error) {
		return []string{filepath.Join(c.MkDir(), "vanished")}, nil
	})

	_, archivePath, cleanup, err := s.newCreator(c, s.modelServicesFor()).Create(c.Context(), "")
	c.Assert(err, tc.ErrorIsNil)
	staged, err := os.ReadFile(archivePath)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(staged, tc.DeepEquals, s.archiveData)
	cleanup()
}

// TestCreateArchiveFailure verifies that a failure creating the archive
// aborts Create and removes the temporary workspace.
func (s *backupsSuite) TestCreateArchiveFailure(c *tc.C) {
	defer s.setupMocks(c).Finish()

	backupDir := c.MkDir()
	boom := errors.New("cannot create archive")

	s.expectFilesToBackUp(c, backupDir)
	s.expectModelConfig(c, backupDir)
	s.expectControllerExport()
	s.controller.EXPECT().GetModelNamespaces(gomock.Any()).Return([]string{s.modelUUID}, nil)
	s.modelServices.EXPECT().Export().Return(s.modelExport)
	s.modelExport.EXPECT().Export(gomock.Any()).Return(&domainexport.ModelExport{
		Version: domainexport.LatestSupportedPayloadVersion(),
		Payload: &modeltypes.ModelExport{},
	}, nil)
	s.PatchValue(&corebackups.Create, func(context.Context, *corebackups.Metadata, corebackups.CreateArgs) (string, error) {
		return "", boom
	})
	_, _, _, err := s.newCreator(c, s.modelServicesFor()).Create(c.Context(), "")
	c.Assert(err, tc.ErrorIs, boom)

	s.assertNoArchive(c, backupDir)
}

// TestCreateMachineUUIDFailure verifies that a failure resolving the
// controller machine UUID aborts Create before an archive is published.
func (s *backupsSuite) TestCreateMachineUUIDFailure(c *tc.C) {
	defer s.setupMocks(c).Finish()

	backupDir := c.MkDir()
	s.expectFilesToBackUp(c, backupDir)
	s.expectModelConfig(c, backupDir)
	s.expectControllerExport()
	s.controller.EXPECT().GetModelNamespaces(gomock.Any()).Return([]string{}, nil)

	ctrl := gomock.NewController(c)
	failing := NewMockMachineService(ctrl)
	failing.EXPECT().GetMachineUUID(gomock.Any(), machine.Name("0")).Return(machine.UUID(""), errors.New("uuid unavailable"))

	cfg := s.newCreatorConfig(c, s.modelServicesFor())
	cfg.ControllerModelMachineService = failing
	_, _, cleanup, err := s.newCreatorFromConfig(c, cfg).Create(c.Context(), "")
	c.Check(err, tc.ErrorMatches, "recording controller machine instance ID: retrieving controller machine UUID: uuid unavailable")
	c.Check(cleanup, tc.IsNil)
	s.assertNoArchive(c, backupDir)
}

// TestCreateMachineInstanceIDFailure verifies that a failure resolving the
// controller machine cloud instance ID aborts Create before an archive is
// published.
func (s *backupsSuite) TestCreateMachineInstanceIDFailure(c *tc.C) {
	defer s.setupMocks(c).Finish()

	backupDir := c.MkDir()
	s.expectFilesToBackUp(c, backupDir)
	s.expectModelConfig(c, backupDir)
	s.expectControllerExport()
	s.controller.EXPECT().GetModelNamespaces(gomock.Any()).Return([]string{}, nil)

	ctrl := gomock.NewController(c)
	failing := NewMockMachineService(ctrl)
	failing.EXPECT().GetMachineUUID(gomock.Any(), machine.Name("0")).Return(machine.UUID("controller-machine-uuid"), nil)
	failing.EXPECT().GetInstanceID(gomock.Any(), machine.UUID("controller-machine-uuid")).Return(instance.Id(""), errors.New("instance unavailable"))

	cfg := s.newCreatorConfig(c, s.modelServicesFor())
	cfg.ControllerModelMachineService = failing
	_, _, cleanup, err := s.newCreatorFromConfig(c, cfg).Create(c.Context(), "")
	c.Check(err, tc.ErrorMatches, "recording controller machine instance ID: retrieving controller machine cloud instance ID: instance unavailable")
	c.Check(cleanup, tc.IsNil)
	s.assertNoArchive(c, backupDir)
}

// TestCreateEmptyMachineInstanceID verifies that an empty controller
// machine cloud instance ID aborts Create before an archive is published.
func (s *backupsSuite) TestCreateEmptyMachineInstanceID(c *tc.C) {
	defer s.setupMocks(c).Finish()

	backupDir := c.MkDir()
	s.expectFilesToBackUp(c, backupDir)
	s.expectModelConfig(c, backupDir)
	s.expectControllerExport()
	s.controller.EXPECT().GetModelNamespaces(gomock.Any()).Return([]string{}, nil)

	ctrl := gomock.NewController(c)
	empty := NewMockMachineService(ctrl)
	empty.EXPECT().GetMachineUUID(gomock.Any(), machine.Name("0")).Return(machine.UUID("controller-machine-uuid"), nil)
	empty.EXPECT().GetInstanceID(gomock.Any(), machine.UUID("controller-machine-uuid")).Return(instance.Id(""), nil)

	cfg := s.newCreatorConfig(c, s.modelServicesFor())
	cfg.ControllerModelMachineService = empty
	_, _, cleanup, err := s.newCreatorFromConfig(c, cfg).Create(c.Context(), "")
	c.Check(err, tc.ErrorMatches, "recording controller machine instance ID: controller machine cloud instance ID is empty")
	c.Check(cleanup, tc.IsNil)
	s.assertNoArchive(c, backupDir)
}

// TestCreateEmptyMachineBase verifies that an empty controller machine base
// aborts Create before an archive is published.
func (s *backupsSuite) TestCreateEmptyMachineBase(c *tc.C) {
	defer s.setupMocks(c).Finish()

	backupDir := c.MkDir()
	s.expectFilesToBackUp(c, backupDir)
	s.expectModelConfig(c, backupDir)
	s.expectControllerExport()
	s.controller.EXPECT().GetModelNamespaces(gomock.Any()).Return([]string{}, nil)

	ctrl := gomock.NewController(c)
	empty := NewMockMachineService(ctrl)
	empty.EXPECT().GetMachineUUID(gomock.Any(), machine.Name("0")).Return(machine.UUID("controller-machine-uuid"), nil)
	empty.EXPECT().GetInstanceID(gomock.Any(), machine.UUID("controller-machine-uuid")).Return(instance.Id("inst-controller-0"), nil)
	empty.EXPECT().GetMachineBase(gomock.Any(), machine.Name("0")).Return(corebase.Base{}, nil)

	cfg := s.newCreatorConfig(c, s.modelServicesFor())
	cfg.ControllerModelMachineService = empty
	_, _, cleanup, err := s.newCreatorFromConfig(c, cfg).Create(c.Context(), "")
	c.Check(err, tc.ErrorMatches, "recording controller machine base: controller machine base is empty")
	c.Check(cleanup, tc.IsNil)
	s.assertNoArchive(c, backupDir)
}

// TestCreateMachineBaseFailure verifies that a failure resolving the
// controller machine base through the machine service aborts Create
// before an archive is published, carrying the service error as the
// cause. The failure happens after staging, so no staged dumps may be
// left behind either.
func (s *backupsSuite) TestCreateMachineBaseFailure(c *tc.C) {
	defer s.setupMocks(c).Finish()

	backupDir := c.MkDir()
	s.expectFilesToBackUp(c, backupDir)
	s.expectModelConfig(c, backupDir)
	s.expectControllerExport()
	s.controller.EXPECT().GetModelNamespaces(gomock.Any()).Return([]string{}, nil)

	ctrl := gomock.NewController(c)
	failing := NewMockMachineService(ctrl)
	failing.EXPECT().GetMachineUUID(gomock.Any(), machine.Name("0")).Return(machine.UUID("controller-machine-uuid"), nil)
	failing.EXPECT().GetInstanceID(gomock.Any(), machine.UUID("controller-machine-uuid")).Return(instance.Id("inst-controller-0"), nil)
	baseErr := errors.New("base unavailable")
	failing.EXPECT().GetMachineBase(gomock.Any(), machine.Name("0")).Return(corebase.Base{}, baseErr)

	cfg := s.newCreatorConfig(c, s.modelServicesFor())
	cfg.ControllerModelMachineService = failing
	_, _, cleanup, err := s.newCreatorFromConfig(c, cfg).Create(c.Context(), "")
	c.Assert(err, tc.ErrorIs, baseErr)
	c.Check(cleanup, tc.IsNil)
	s.assertNoArchive(c, backupDir)
}

// TestCreateNoMachineMetadataRecordsEmpty verifies that the machineless
// implementations injected by the Kubernetes manifold wiring record no
// instance ID or base and never query machine metadata.
func (s *backupsSuite) TestCreateNoMachineMetadataRecordsEmpty(c *tc.C) {
	defer s.setupMocks(c).Finish()

	backupDir := c.MkDir()
	s.expectFilesToBackUp(c, backupDir)
	s.expectArchiveCreation(c, backupDir)
	s.expectModelConfig(c, backupDir)
	s.expectControllerExport()
	s.controller.EXPECT().GetModelNamespaces(gomock.Any()).Return([]string{}, nil)

	// The machineless implementations must not query the machine service:
	// a machine metadata query would fail the request. A fresh mock with
	// no expectations fails the test on any call.
	ctrl := gomock.NewController(c)
	cfg := s.newCreatorConfig(c, s.modelServicesFor())
	cfg.MachineTag = names.NewControllerAgentTag("0")
	cfg.MachineInstanceIDGetter = NoMachineInstanceID
	cfg.MachineBaseGetter = NoMachineBase
	cfg.ControllerModelMachineService = NewMockMachineService(ctrl)
	meta, _, cleanup, err := s.newCreatorFromConfig(c, cfg).Create(c.Context(), "")
	c.Assert(err, tc.ErrorIsNil)
	c.Cleanup(cleanup)

	c.Check(meta.Controller.MachineID, tc.Equals, "0")
	c.Check(meta.Controller.MachineInstanceID, tc.Equals, "")
	c.Check(meta.Origin.Base, tc.Equals, "")
}

// TestCreateNonZeroControllerMachine verifies that metadata resolution
// follows the agent's own machine tag: HA controllers run on machines
// other than 0, so the instance ID must not be resolved from a hardcoded
// or first controller machine.
func (s *backupsSuite) TestCreateNonZeroControllerMachine(c *tc.C) {
	defer s.setupMocks(c).Finish()

	backupDir := c.MkDir()
	s.expectFilesToBackUp(c, backupDir)
	s.expectArchiveCreation(c, backupDir)
	s.expectModelConfig(c, backupDir)
	// This controller is machine 3 of an HA pair with machine 0.
	s.expectControllerExport("0", "3")
	s.controller.EXPECT().GetModelNamespaces(gomock.Any()).Return([]string{}, nil)

	// Strict: the lookup must use the agent's machine name (3), not a
	// hardcoded or first controller machine.
	s.machineService.EXPECT().GetMachineUUID(gomock.Any(), machine.Name("3")).Return(machine.UUID("machine-3-uuid"), nil)
	s.machineService.EXPECT().GetInstanceID(gomock.Any(), machine.UUID("machine-3-uuid")).Return(instance.Id("inst-controller-3"), nil)
	s.machineService.EXPECT().GetMachineBase(gomock.Any(), machine.Name("3")).Return(corebase.MustParseBaseFromString("ubuntu@24.04"), nil)

	cfg := s.newCreatorConfig(c, s.modelServicesFor())
	cfg.MachineTag = names.NewMachineTag("3")
	meta, _, cleanup, err := s.newCreatorFromConfig(c, cfg).Create(c.Context(), "")
	c.Assert(err, tc.ErrorIsNil)
	c.Cleanup(cleanup)

	c.Check(meta.Controller.MachineID, tc.Equals, "3")
	c.Check(meta.Controller.MachineInstanceID, tc.Equals, "inst-controller-3")
}

// stubObjectStore serves objects from memory, keyed by full SHA-256,
// standing in for an S3-backed object store: nothing reads them from
// the local filesystem.
type stubObjectStore struct {
	objects map[string][]byte
}

func (s *stubObjectStore) GetBySHA256Prefix(_ context.Context, sha256 string) (io.ReadCloser, objectstore.Digest, error) {
	content, ok := s.objects[sha256]
	if !ok {
		return nil, objectstore.Digest{}, objectstoreerrors.ObjectNotFound
	}
	sha384sum := sha512.Sum384(content)
	return io.NopCloser(bytes.NewReader(content)), objectstore.Digest{
		SHA256: sha256,
		SHA384: hex.EncodeToString(sha384sum[:]),
		Size:   int64(len(content)),
	}, nil
}
