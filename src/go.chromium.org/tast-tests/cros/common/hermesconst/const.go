// Copyright 2021 The ChromiumOS Authors
// Use of this source code is governed by a BSD-style license that can be
// found in the LICENSE file.

// Package hermesconst defines the constants for Hermes
// https://chromium.googlesource.com/chromiumos/platform2/+/HEAD/hermes/README.md
// This package is defined under common/ as they might be used in both
// local and remote tests.
package hermesconst

// Choose test type
const (
	HermesOnly  = "hermes_only"
	HermesAndMM = "hermes_and_mm"
)

// Hermes D-Bus constants.
const (
	DBusHermesManagerPath      = "/org/chromium/Hermes/Manager"
	DBusHermesService          = "org.chromium.Hermes"
	DBusHermesManagerInterface = "org.chromium.Hermes.Manager"
	DBusHermesEuiccInterface   = "org.chromium.Hermes.Euicc"
	DBusHermesProfileInterface = "org.chromium.Hermes.Profile"
)

// Hermes.Euicc properties
const (
	ManagerPropertyAvailableEuiccs = "AvailableEuiccs"
)

// Hermes.Euicc methods
const (
	EuiccMethodInstallPendingProfile            = "InstallPendingProfile"
	EuiccMethodInstallProfileFromActivationCode = "InstallProfileFromActivationCode"
	EuiccMethodIsTestEuicc                      = "IsTestEuicc"
	EuiccMethodRefreshInstalledProfiles         = "RefreshInstalledProfiles"
	EuiccMethodRefreshSmdxProfiles              = "RefreshSmdxProfiles"
	EuiccMethodRequestPendingProfiles           = "RequestPendingProfiles"
	EuiccMethodResetMemory                      = "ResetMemory"
	EuiccMethodSetTestMode                      = "SetTestMode"
	EuiccMethodUseTestCerts                     = "UseTestCerts"
	EuiccMethodUninstallProfile                 = "UninstallProfile"
)

// Hermes.Euicc properties
const (
	EuiccPropertyEid                         = "Eid"
	EuiccPropertyInstalledProfiles           = "InstalledProfiles"
	EuiccPropertyPendingProfiles             = "PendingProfiles"
	EuiccPropertyProfileRefreshedAtLeastOnce = "ProfilesRefreshedAtLeastOnce"
)

// Hermes.Profile methods
const (
	ProfileMethodEnable  = "Enable"
	ProfileMethodDisable = "Disable"
	ProfileMethodRename  = "Rename"
)

// Hermes.Profile properties
const (
	ProfilePropertyActivationCode  = "ActivationCode"
	ProfilePropertyState           = "State"
	ProfilePropertyClass           = "ProfileClass"
	ProfilePropertyIccid           = "Iccid"
	ProfilePropertyNickname        = "Nickname"
	ProfilePropertyServiceProvider = "ServiceProvider"
)

// States that a Hermes profile can be in
const (
	ProfileStatePending  = 0
	ProfileStateDisabled = 1
	ProfileStateEnabled  = 2
)

// Types of eSIM profiles
const (
	ProfileClassTest         = 0
	ProfileClassProvisioning = 1
	ProfileClassOperational  = 2
)

// Options for org.chromium.Hermes.Euicc.ResetMemory.
const (
	ResetMemoryDeleteOperationalProfiles     = 1
	ResetMemoryDeleteFieldLoadedTestProfiles = 2
)

// Google SMDS Server address, passing an empty |root_smds| will use default lpa.ds.gsma.com.
const (
	RootSmdsAddress = "1$prod.smds.rsp.goog$"
)

// Hermes D-Bus error names.
const (
	ErrorMalformedResponse    = "org.chromium.Hermes.Error.MalformedResponse"
	ErrorNeedConfirmationCode = "org.chromium.Hermes.Error.NeedConfirmationCode"
	ErrorTestProfileInProd    = "org.chromium.Hermes.Error.TestProfileInProd"
	ErrorUnknown              = "org.chromium.Hermes.Error.Unknown"
	ErrorUnsupported          = "org.chromium.Hermes.Error.Unsupported"
)
