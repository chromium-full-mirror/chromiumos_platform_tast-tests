// Copyright 2021 The ChromiumOS Authors
// Use of this source code is governed by a BSD-style license that can be
// found in the LICENSE file.

package hermes

import (
	"context"
	"strconv"
	"time"

	"github.com/godbus/dbus/v5"

	"go.chromium.org/tast-tests/cros/common/hermesconst"
	"go.chromium.org/tast-tests/cros/local/dbusutil"
	"go.chromium.org/tast/core/errors"
	"go.chromium.org/tast/core/testing"
)

// EUICC wraps a Hermes.EUICC DBus object.
type EUICC struct {
	*dbusutil.DBusObject
}

// NewEUICC returns a DBusObject for the euiccNum'th (zero based) eSIM.
func NewEUICC(ctx context.Context, euiccNum int) (*EUICC, error) {
	h, err := GetHermesManager(ctx)
	if err != nil {
		return nil, errors.Wrap(err, "could not get Hermes Manager DBus object")
	}

	props, err := dbusutil.NewDBusProperties(ctx, h.DBusObject)
	if err != nil {
		return nil, errors.Wrap(err, "unable to get Hermes manager properties")
	}
	euiccPaths, err := props.GetObjectPaths(hermesconst.ManagerPropertyAvailableEuiccs)
	if err != nil {
		return nil, errors.Wrap(err, "unable to get available euiccs")
	}
	if euiccNum >= len(euiccPaths) {
		return nil, errors.Errorf("only %d eSIM's available, cannot find eSIM number %d", len(euiccPaths), euiccNum)
	}
	obj, err := dbusutil.NewDBusObject(ctx, hermesconst.DBusHermesService, hermesconst.DBusHermesEuiccInterface, euiccPaths[euiccNum])
	if err != nil {
		return nil, errors.Wrap(err, "unable to get EUICC object")
	}
	return &EUICC{obj}, nil
}

func (e *EUICC) filterProfiles(ctx context.Context, paths []dbus.ObjectPath, desiredStates []int) ([]Profile, error) {
	var profiles []Profile
	for _, profilePath := range paths {
		obj, err := dbusutil.NewDBusObject(ctx, hermesconst.DBusHermesService, hermesconst.DBusHermesProfileInterface, profilePath)
		if err != nil {
			return nil, errors.Wrap(err, "unable to get dbus object for profile")
		}
		p := Profile{obj}
		s := hermesconst.ProfileStatePending
		if err = p.Property(ctx, hermesconst.ProfilePropertyState, &s); err != nil {
			return nil, errors.Wrap(err, "unable to get profile state")
		}
		for _, desiredState := range desiredStates {
			if s == desiredState {
				profiles = append(profiles, p)
			}
		}
	}
	return profiles, nil
}

// InstalledProfiles reads the eSIM, and returns the installed profiles in the eSIM.
func (e *EUICC) InstalledProfiles(ctx context.Context, shouldNotSwitchSlot bool) ([]Profile, error) {
	if err := e.Call(ctx, hermesconst.EuiccMethodRefreshInstalledProfiles, shouldNotSwitchSlot).Err; err != nil {
		return nil, errors.Wrap(err, "unable to request installed profiles")
	}
	props, err := dbusutil.NewDBusProperties(ctx, e.DBusObject)
	if err != nil {
		return nil, errors.Wrap(err, "unable to get euicc properties")
	}
	profilePaths, err := props.GetObjectPaths(hermesconst.EuiccPropertyInstalledProfiles)
	if err != nil {
		return nil, errors.Wrap(err, "unable to get installed profiles")
	}
	return e.filterProfiles(ctx, profilePaths, []int{hermesconst.ProfileStateEnabled, hermesconst.ProfileStateDisabled})
}

// RefreshSmdxProfiles contacts the SMDX, and returns newly found pending profiles.
func (e *EUICC) RefreshSmdxProfiles(ctx context.Context, rootSMDX string, shouldNotSwitchSlot bool) ([]Profile, error) {
	response := e.Call(ctx, hermesconst.EuiccMethodRefreshSmdxProfiles, rootSMDX, shouldNotSwitchSlot)
	if response.Err != nil {
		return nil, errors.Wrap(response.Err, "unable to refresh SMDX profiles")
	}
	return e.filterProfiles(ctx, response.Body[0].([]dbus.ObjectPath), []int{hermesconst.ProfileStatePending})
}

// EnabledProfile reads the eSIM, and returns the enabled Profile of the eSIM if found.
func (e *EUICC) EnabledProfile(ctx context.Context) (*Profile, error) {
	profiles, err := e.InstalledProfiles(ctx, false)
	if err != nil {
		return nil, errors.Wrap(err, "failed to get installed profiles")
	}

	for _, profile := range profiles {
		props, err := dbusutil.NewDBusProperties(ctx, profile.DBusObject)
		if err != nil {
			return nil, errors.Wrap(err, "unable to get profile properties")
		}
		state, err := props.GetInt32(hermesconst.ProfilePropertyState)
		if err != nil {
			return nil, errors.Wrap(err, "failed to read profiles state")
		}
		if state == hermesconst.ProfileStateEnabled {
			return &profile, nil
		}
	}
	return nil, nil
}

// GetEUICC will return a EUICC dbus object and its slot number. If findTestEuicc is set, a test eUICC will be returned, else a prod eUICC will be returned.
func GetEUICC(ctx context.Context, findTestEuicc bool) (*EUICC, int, error) {
	euiccPaths, err := GetEUICCPaths(ctx)
	if err != nil {
		return nil, -1, errors.Wrap(err, "unable to get available euiccs")
	}

	euiccType := "prod"
	if findTestEuicc {
		euiccType = "test"
	}

	for _, euiccPath := range euiccPaths {
		obj, err := dbusutil.NewDBusObject(ctx, hermesconst.DBusHermesService, hermesconst.DBusHermesEuiccInterface, euiccPath)
		if err != nil {
			return nil, -1, errors.Wrap(err, "unable to get EUICC object")
		}
		response := obj.Call(ctx, hermesconst.EuiccMethodIsTestEuicc)
		if response.Err != nil || len(response.Body) != 1 {
			continue
		}
		if isTestEuicc, ok := response.Body[0].(bool); !ok || isTestEuicc != findTestEuicc {
			continue
		}

		testing.ContextLogf(ctx, "Found %s EUICC on path: %s", euiccType, euiccPath)
		slot, err := strconv.Atoi(string(euiccPath)[len(string(euiccPath))-1:])
		if err != nil {
			return nil, -1, errors.Wrap(err, "couldn't get euicc slot number")
		}
		return &EUICC{obj}, slot, nil
	}

	return nil, -1, errors.Wrapf(err, "no %s euicc found", euiccType)
}

// WaitForEUICC polls until Hermes exports an EUICC object on DBUS
func WaitForEUICC(ctx context.Context, findTestEuicc bool) (*EUICC, int, error) {
	if err := testing.Poll(ctx, func(ctx context.Context) error {
		_, _, err := GetEUICC(ctx, findTestEuicc)
		if err != nil {
			return errors.Wrap(err, "failed to find EUICC")
		}
		return nil
	}, &testing.PollOptions{
		Timeout:  30 * time.Second,
		Interval: 200 * time.Millisecond,
	}); err != nil {
		return nil, -1, errors.Wrap(err, "failed to find EUICC")
	}
	return GetEUICC(ctx, findTestEuicc)
}

// Eid returns the profile's Eid.
func (e *EUICC) Eid(ctx context.Context) (string, error) {
	return e.getStringProperty(ctx, hermesconst.EuiccPropertyEid)
}

func (e *EUICC) getStringProperty(ctx context.Context, propertyName string) (string, error) {
	props, err := dbusutil.NewDBusProperties(ctx, e.DBusObject)
	if err != nil {
		return "", errors.Wrap(err, "failed to read euicc properties")
	}
	value, err := props.GetString(propertyName)
	if err != nil {
		return "", errors.Wrapf(err, "failed to read euicc property %s", propertyName)
	}
	return value, nil
}

// ResetMemory erases all profiles on the EUICC.
func (e *EUICC) ResetMemory(ctx context.Context) error {
	// Disable any active profile before clearing memory (b/257938384)
	if err := e.DisableProfile(ctx); err != nil {
		return errors.Wrap(err, "failed to disable enabled profile")
	}

	if err := e.DBusObject.Call(ctx, hermesconst.EuiccMethodResetMemory, 1 /*deleteOperationalProfiles*/).Err; err != nil {
		return errors.Wrap(err, "failed to reset EUICC")
	}

	return nil
}

// DisableProfile disables the currently enabled profile (if any).
func (e *EUICC) DisableProfile(ctx context.Context) error {
	p, err := e.EnabledProfile(ctx)
	if err != nil {
		return errors.Wrap(err, "failed to get enabled profile")
	}

	if p == nil {
		return nil
	}
	testing.ContextLog(ctx, "Disabling profile: ", p)
	if err := p.Call(ctx, hermesconst.ProfileMethodDisable).Err; err != nil {
		return errors.Wrapf(err, "failed to disable profile: %v", p)
	}
	return nil
}

// EnableAnyProfile enables any profile (if any).
func (e *EUICC) EnableAnyProfile(ctx context.Context) error {
	p, err := e.EnabledProfile(ctx)
	if err != nil {
		return errors.Wrap(err, "could not read profile status")
	}

	if p != nil {
		return nil
	}

	// Skip the following if p is not nil
	profiles, err := e.InstalledProfiles(ctx, true)
	if err != nil {
		return errors.Wrap(err, "failed to get installed profiles")
	}
	if len(profiles) < 1 {
		return errors.Wrap(err, "no profiles found on euicc - expected atleast one installed profile")
	}
	if err := profiles[0].Call(ctx, hermesconst.ProfileMethodEnable).Err; err != nil {
		return errors.Wrap(err, "failed to enable profile")

	}
	return nil
}

// RestoreEnabledProfile restores the eSIM so that p is the enabled profile,
// or so that no profile is enabled if p is nil. It is intended to be used in
// test cleanup with a profile previously returned by EnabledProfile.
// Any other enabled profile is explicitly disabled before p is enabled,
// since implicit profile switching is unreliable on some eUICCs
// (b/169946663).
func (e *EUICC) RestoreEnabledProfile(ctx context.Context, p *Profile) error {
	if p == nil {
		return e.DisableProfile(ctx)
	}

	var disableErr error
	enabled, err := e.EnabledProfile(ctx)
	if err != nil {
		// Do not abort on a transient failure; still try to enable p.
		testing.ContextLogf(ctx, "Failed to read enabled profile, still trying to enable %v: %v", p, err)
	} else if enabled != nil {
		if enabled.ObjectPath() == p.ObjectPath() {
			testing.ContextLogf(ctx, "Profile %v is already enabled", p)
			return nil
		}
		testing.ContextLog(ctx, "Disabling profile ", enabled)
		if disableErr = enabled.Call(ctx, hermesconst.ProfileMethodDisable).Err; disableErr != nil {
			// Still try to enable p; the eUICC may implicitly disable the other profile.
			testing.ContextLogf(ctx, "Failed to disable profile %v: %v", enabled, disableErr)
		}
	}

	testing.ContextLog(ctx, "Enabling profile ", p)
	enableErr := p.Call(ctx, hermesconst.ProfileMethodEnable).Err
	if err := CheckProperty(ctx, p.DBusObject, hermesconst.ProfilePropertyState, int32(hermesconst.ProfileStateEnabled)); err != nil {
		if enableErr != nil {
			err = enableErr
		}
		if disableErr != nil {
			return errors.Wrapf(err, "failed to enable profile %v (prior disable of %v also failed: %v)", p, enabled, disableErr)
		}
		return errors.Wrapf(err, "failed to enable profile %v", p)
	}
	if enableErr != nil {
		testing.ContextLogf(ctx, "Enable of %v returned an error, but the profile is enabled: %v", p, enableErr)
	}
	return nil
}
