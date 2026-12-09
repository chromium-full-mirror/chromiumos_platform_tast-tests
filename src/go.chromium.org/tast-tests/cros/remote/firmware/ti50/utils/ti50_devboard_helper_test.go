// Copyright 2026 The ChromiumOS Authors
// Use of this source code is governed by a BSD-style license that can be
// found in the LICENSE file.

package utils

import (
	"testing"
	"time"

	"go.chromium.org/tast-tests/cros/common/firmware/ti50"
)

func newGpioEvents(events ...GpioEvent) GpioEvents {
	ge := GpioEvents{
		Events: make(map[ti50.GpioName][]GpioEvent),
		Sorted: append([]GpioEvent(nil), events...),
	}
	for _, ev := range events {
		ge.Events[ev.Name] = append(ge.Events[ev.Name], ev)
	}
	return ge
}

func assertGpioEvent(t *testing.T, got, want *GpioEvent) {
	t.Helper()
	if want == nil {
		if got != nil {
			t.Fatalf("got %+v, want nil", *got)
		}
		return
	}
	if got == nil {
		t.Fatalf("got nil, want %+v", *want)
	}
	if *got != *want {
		t.Fatalf("got %+v, want %+v", *got, *want)
	}
}

func TestGpioEventEdgeChecks(t *testing.T) {
	rise := GpioEvent{Name: ti50.GpioTi50EcRstL, Edge: GpioEdgeRising, TimestampUS: 1000}
	fall := GpioEvent{Name: ti50.GpioTi50EcRstL, Edge: GpioEdgeFalling, TimestampUS: 2000}

	if !rise.IsRiseOf(ti50.GpioTi50EcRstL) {
		t.Errorf("IsRiseOf(%s) = false for %+v, want true", ti50.GpioTi50EcRstL, rise)
	}
	if rise.IsRiseOf(ti50.GpioTi50ResetL) {
		t.Errorf("IsRiseOf(%s) = true for %+v, want false", ti50.GpioTi50ResetL, rise)
	}
	if rise.IsFallOf(ti50.GpioTi50EcRstL) {
		t.Errorf("IsFallOf(%s) = true for %+v, want false", ti50.GpioTi50EcRstL, rise)
	}

	if !fall.IsFallOf(ti50.GpioTi50EcRstL) {
		t.Errorf("IsFallOf(%s) = false for %+v, want true", ti50.GpioTi50EcRstL, fall)
	}
	if fall.IsFallOf(ti50.GpioTi50ResetL) {
		t.Errorf("IsFallOf(%s) = true for %+v, want false", ti50.GpioTi50ResetL, fall)
	}
	if fall.IsRiseOf(ti50.GpioTi50EcRstL) {
		t.Errorf("IsRiseOf(%s) = true for %+v, want false", ti50.GpioTi50EcRstL, fall)
	}
}

func TestGpioEventsFindFirst(t *testing.T) {
	ev0 := GpioEvent{Name: ti50.GpioTi50ResetL, Edge: GpioEdgeRising, TimestampUS: 500}
	ev1 := GpioEvent{Name: ti50.GpioTi50EcRstL, Edge: GpioEdgeFalling, TimestampUS: 1000}
	ev2 := GpioEvent{Name: ti50.GpioTi50EcRstL, Edge: GpioEdgeRising, TimestampUS: 11000}
	ev3 := GpioEvent{Name: ti50.GpioTi50ResetL, Edge: GpioEdgeRising, TimestampUS: 15000}
	ev4 := GpioEvent{Name: ti50.GpioTi50EcRstL, Edge: GpioEdgeFalling, TimestampUS: 20000}
	ev5 := GpioEvent{Name: ti50.GpioTi50EcRstL, Edge: GpioEdgeRising, TimestampUS: 25000}
	events := newGpioEvents(ev0, ev1, ev2, ev3, ev4, ev5)

	tests := []struct {
		name   string
		events GpioEvents
		gpio   ti50.GpioName
		edge   GpioEdge
		want   *GpioEvent
	}{
		{
			name:   "first_falling_of_multiple",
			events: events,
			gpio:   ti50.GpioTi50EcRstL,
			edge:   GpioEdgeFalling,
			want:   &ev1,
		},
		{
			name:   "first_rising_of_multiple",
			events: events,
			gpio:   ti50.GpioTi50EcRstL,
			edge:   GpioEdgeRising,
			want:   &ev2,
		},
		{
			name:   "only_rising_find_rising",
			events: events,
			gpio:   ti50.GpioTi50ResetL,
			edge:   GpioEdgeRising,
			want:   &ev0,
		},
		{
			name:   "edge_not_present",
			events: events,
			gpio:   ti50.GpioTi50ResetL,
			edge:   GpioEdgeFalling,
			want:   nil,
		},
		{
			name:   "gpio_not_present",
			events: events,
			gpio:   ti50.GpioTi50PltRstL,
			edge:   GpioEdgeFalling,
			want:   nil,
		},
		{
			name:   "empty_events",
			events: GpioEvents{},
			gpio:   ti50.GpioTi50EcRstL,
			edge:   GpioEdgeFalling,
			want:   nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.events.FindFirst(tc.gpio, tc.edge)
			assertGpioEvent(t, got, tc.want)
		})
	}
}

func TestGpioEventsFindLast(t *testing.T) {
	fall1 := GpioEvent{Name: ti50.GpioTi50EcRstL, Edge: GpioEdgeFalling, TimestampUS: 1000}
	rise1 := GpioEvent{Name: ti50.GpioTi50EcRstL, Edge: GpioEdgeRising, TimestampUS: 11000}
	fall2 := GpioEvent{Name: ti50.GpioTi50EcRstL, Edge: GpioEdgeFalling, TimestampUS: 20000}
	rise2 := GpioEvent{Name: ti50.GpioTi50EcRstL, Edge: GpioEdgeRising, TimestampUS: 25000}

	singlePulse := newGpioEvents(fall1, rise1)
	twoPulses := newGpioEvents(fall1, rise1, fall2, rise2)
	risingPulses := newGpioEvents(
		GpioEvent{Name: ti50.GpioTi50ResetL, Edge: GpioEdgeRising, TimestampUS: 1000},
		GpioEvent{Name: ti50.GpioTi50ResetL, Edge: GpioEdgeFalling, TimestampUS: 2000},
		GpioEvent{Name: ti50.GpioTi50ResetL, Edge: GpioEdgeRising, TimestampUS: 3000},
		GpioEvent{Name: ti50.GpioTi50ResetL, Edge: GpioEdgeFalling, TimestampUS: 4000},
	)
	lastResetRise := GpioEvent{Name: ti50.GpioTi50ResetL, Edge: GpioEdgeRising, TimestampUS: 3000}
	onlyFalling := newGpioEvents(fall1)

	tests := []struct {
		name   string
		events GpioEvents
		gpio   ti50.GpioName
		edge   GpioEdge
		want   *GpioEvent
	}{
		{
			name:   "falling_followed_by_rising",
			events: singlePulse,
			gpio:   ti50.GpioTi50EcRstL,
			edge:   GpioEdgeFalling,
			want:   &fall1,
		},
		{
			name:   "last_falling_of_multiple_followed_by_rising",
			events: twoPulses,
			gpio:   ti50.GpioTi50EcRstL,
			edge:   GpioEdgeFalling,
			want:   &fall2,
		},
		{
			name:   "last_rising_at_end",
			events: twoPulses,
			gpio:   ti50.GpioTi50EcRstL,
			edge:   GpioEdgeRising,
			want:   &rise2,
		},
		{
			name:   "last_rising_followed_by_falling",
			events: risingPulses,
			gpio:   ti50.GpioTi50ResetL,
			edge:   GpioEdgeRising,
			want:   &lastResetRise,
		},
		{
			name:   "single_matching_event",
			events: onlyFalling,
			gpio:   ti50.GpioTi50EcRstL,
			edge:   GpioEdgeFalling,
			want:   &fall1,
		},
		{
			name:   "edge_not_present",
			events: onlyFalling,
			gpio:   ti50.GpioTi50EcRstL,
			edge:   GpioEdgeRising,
			want:   nil,
		},
		{
			name:   "gpio_not_present",
			events: twoPulses,
			gpio:   ti50.GpioTi50PltRstL,
			edge:   GpioEdgeFalling,
			want:   nil,
		},
		{
			name:   "empty_events",
			events: GpioEvents{},
			gpio:   ti50.GpioTi50EcRstL,
			edge:   GpioEdgeFalling,
			want:   nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.events.FindLast(tc.gpio, tc.edge)
			assertGpioEvent(t, got, tc.want)
		})
	}
}

func TestGpioEventsFindLastBefore(t *testing.T) {
	ev1 := GpioEvent{Name: ti50.GpioTi50EcRstL, Edge: GpioEdgeFalling, TimestampUS: 1000}
	ev2 := GpioEvent{Name: ti50.GpioTi50EcRstL, Edge: GpioEdgeRising, TimestampUS: 2000}
	ev3 := GpioEvent{Name: ti50.GpioTi50EcRstL, Edge: GpioEdgeFalling, TimestampUS: 3000}
	ev4 := GpioEvent{Name: ti50.GpioTi50EcRstL, Edge: GpioEdgeRising, TimestampUS: 4000}
	other1 := GpioEvent{Name: ti50.GpioTi50ResetL, Edge: GpioEdgeRising, TimestampUS: 1500}
	other2 := GpioEvent{Name: ti50.GpioTi50ResetL, Edge: GpioEdgeFalling, TimestampUS: 3500}
	events := newGpioEvents(ev1, other1, ev2, ev3, other2, ev4)

	tests := []struct {
		name   string
		events GpioEvents
		target GpioEvent
		gpio   ti50.GpioName
		want   *GpioEvent
	}{
		{
			name:   "between_events_with_later_events_present",
			events: events,
			target: GpioEvent{TimestampUS: 2500},
			gpio:   ti50.GpioTi50EcRstL,
			want:   &ev2,
		},
		{
			name:   "strictly_before_matching_timestamp",
			events: events,
			target: ev3,
			gpio:   ti50.GpioTi50EcRstL,
			want:   &ev2,
		},
		{
			name:   "after_all_events",
			events: events,
			target: GpioEvent{TimestampUS: 5000},
			gpio:   ti50.GpioTi50EcRstL,
			want:   &ev4,
		},
		{
			name:   "cross_gpio_target",
			events: events,
			target: other2,
			gpio:   ti50.GpioTi50EcRstL,
			want:   &ev3,
		},
		{
			name:   "at_first_event_returns_nil",
			events: events,
			target: ev1,
			gpio:   ti50.GpioTi50EcRstL,
			want:   nil,
		},
		{
			name:   "before_all_events_returns_nil",
			events: events,
			target: GpioEvent{TimestampUS: 500},
			gpio:   ti50.GpioTi50EcRstL,
			want:   nil,
		},
		{
			name:   "gpio_not_present",
			events: events,
			target: GpioEvent{TimestampUS: 5000},
			gpio:   ti50.GpioTi50PltRstL,
			want:   nil,
		},
		{
			name:   "empty_events",
			events: GpioEvents{},
			target: GpioEvent{TimestampUS: 5000},
			gpio:   ti50.GpioTi50EcRstL,
			want:   nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.events.FindLastBefore(tc.target, tc.gpio)
			assertGpioEvent(t, got, tc.want)
		})
	}
}

func TestGpioEventsFindFirstAfter(t *testing.T) {
	ev1 := GpioEvent{Name: ti50.GpioTi50EcRstL, Edge: GpioEdgeFalling, TimestampUS: 1000}
	ev2 := GpioEvent{Name: ti50.GpioTi50EcRstL, Edge: GpioEdgeRising, TimestampUS: 2000}
	ev3 := GpioEvent{Name: ti50.GpioTi50EcRstL, Edge: GpioEdgeFalling, TimestampUS: 3000}
	ev4 := GpioEvent{Name: ti50.GpioTi50EcRstL, Edge: GpioEdgeRising, TimestampUS: 4000}
	other1 := GpioEvent{Name: ti50.GpioTi50ResetL, Edge: GpioEdgeRising, TimestampUS: 1500}
	other2 := GpioEvent{Name: ti50.GpioTi50ResetL, Edge: GpioEdgeFalling, TimestampUS: 3500}
	events := newGpioEvents(ev1, other1, ev2, ev3, other2, ev4)

	tests := []struct {
		name   string
		events GpioEvents
		target GpioEvent
		gpio   ti50.GpioName
		want   *GpioEvent
	}{
		{
			name:   "strictly_after_matching_timestamp",
			events: events,
			target: ev1,
			gpio:   ti50.GpioTi50EcRstL,
			want:   &ev2,
		},
		{
			name:   "between_events",
			events: events,
			target: GpioEvent{TimestampUS: 2500},
			gpio:   ti50.GpioTi50EcRstL,
			want:   &ev3,
		},
		{
			name:   "before_all_events",
			events: events,
			target: GpioEvent{TimestampUS: 500},
			gpio:   ti50.GpioTi50EcRstL,
			want:   &ev1,
		},
		{
			name:   "cross_gpio_target",
			events: events,
			target: other1,
			gpio:   ti50.GpioTi50EcRstL,
			want:   &ev2,
		},
		{
			name:   "at_last_event_returns_nil",
			events: events,
			target: ev4,
			gpio:   ti50.GpioTi50EcRstL,
			want:   nil,
		},
		{
			name:   "after_all_events_returns_nil",
			events: events,
			target: GpioEvent{TimestampUS: 5000},
			gpio:   ti50.GpioTi50EcRstL,
			want:   nil,
		},
		{
			name:   "gpio_not_present",
			events: events,
			target: GpioEvent{TimestampUS: 0},
			gpio:   ti50.GpioTi50PltRstL,
			want:   nil,
		},
		{
			name:   "empty_events",
			events: GpioEvents{},
			target: GpioEvent{TimestampUS: 0},
			gpio:   ti50.GpioTi50EcRstL,
			want:   nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.events.FindFirstAfter(tc.target, tc.gpio)
			assertGpioEvent(t, got, tc.want)
		})
	}
}

func TestGpioEventsFindReturnsCopy(t *testing.T) {
	ev1 := GpioEvent{Name: ti50.GpioTi50EcRstL, Edge: GpioEdgeFalling, TimestampUS: 1000}
	ev2 := GpioEvent{Name: ti50.GpioTi50EcRstL, Edge: GpioEdgeRising, TimestampUS: 2000}
	ev3 := GpioEvent{Name: ti50.GpioTi50EcRstL, Edge: GpioEdgeFalling, TimestampUS: 3000}
	ev4 := GpioEvent{Name: ti50.GpioTi50EcRstL, Edge: GpioEdgeRising, TimestampUS: 4000}
	events := newGpioEvents(ev1, ev2, ev3, ev4)

	mutateAndVerify := func(name string, find func() *GpioEvent, want GpioEvent) {
		t.Run(name, func(t *testing.T) {
			first := find()
			assertGpioEvent(t, first, &want)
			first.Edge = GpioEdge("Mutated")
			first.TimestampUS = 999999
			second := find()
			assertGpioEvent(t, second, &want)
		})
	}

	mutateAndVerify("FindFirst", func() *GpioEvent {
		return events.FindFirst(ti50.GpioTi50EcRstL, GpioEdgeFalling)
	}, ev1)
	mutateAndVerify("FindLast", func() *GpioEvent {
		return events.FindLast(ti50.GpioTi50EcRstL, GpioEdgeFalling)
	}, ev3)
	mutateAndVerify("FindLastBefore", func() *GpioEvent {
		return events.FindLastBefore(ev3, ti50.GpioTi50EcRstL)
	}, ev2)
	mutateAndVerify("FindFirstAfter", func() *GpioEvent {
		return events.FindFirstAfter(ev1, ti50.GpioTi50EcRstL)
	}, ev2)
}

func TestGpioEventsFindLastPulseDuration(t *testing.T) {
	tests := []struct {
		name    string
		events  GpioEvents
		gpio    ti50.GpioName
		edge    GpioEdge
		want    time.Duration
		wantErr bool
	}{
		{
			name: "single_falling_pulse",
			events: newGpioEvents(
				GpioEvent{Name: ti50.GpioTi50EcRstL, Edge: GpioEdgeFalling, TimestampUS: 1000},
				GpioEvent{Name: ti50.GpioTi50EcRstL, Edge: GpioEdgeRising, TimestampUS: 11000},
			),
			gpio: ti50.GpioTi50EcRstL,
			edge: GpioEdgeFalling,
			want: 10 * time.Millisecond,
		},
		{
			name: "multiple_falling_pulses_uses_last",
			events: newGpioEvents(
				GpioEvent{Name: ti50.GpioTi50EcRstL, Edge: GpioEdgeFalling, TimestampUS: 1000},
				GpioEvent{Name: ti50.GpioTi50EcRstL, Edge: GpioEdgeRising, TimestampUS: 21000},
				GpioEvent{Name: ti50.GpioTi50EcRstL, Edge: GpioEdgeFalling, TimestampUS: 30000},
				GpioEvent{Name: ti50.GpioTi50EcRstL, Edge: GpioEdgeRising, TimestampUS: 35000},
			),
			gpio: ti50.GpioTi50EcRstL,
			edge: GpioEdgeFalling,
			want: 5 * time.Millisecond,
		},
		{
			name: "single_rising_pulse",
			events: newGpioEvents(
				GpioEvent{Name: ti50.GpioTi50EcRstL, Edge: GpioEdgeRising, TimestampUS: 5000},
				GpioEvent{Name: ti50.GpioTi50EcRstL, Edge: GpioEdgeFalling, TimestampUS: 12500},
			),
			gpio: ti50.GpioTi50EcRstL,
			edge: GpioEdgeRising,
			want: 7500 * time.Microsecond,
		},
		{
			name: "multiple_rising_pulses_uses_last",
			events: newGpioEvents(
				GpioEvent{Name: ti50.GpioTi50EcRstL, Edge: GpioEdgeRising, TimestampUS: 1000},
				GpioEvent{Name: ti50.GpioTi50EcRstL, Edge: GpioEdgeFalling, TimestampUS: 4000},
				GpioEvent{Name: ti50.GpioTi50EcRstL, Edge: GpioEdgeRising, TimestampUS: 10000},
				GpioEvent{Name: ti50.GpioTi50EcRstL, Edge: GpioEdgeFalling, TimestampUS: 18000},
			),
			gpio: ti50.GpioTi50EcRstL,
			edge: GpioEdgeRising,
			want: 8 * time.Millisecond,
		},
		{
			name: "ignores_other_gpio_events",
			events: newGpioEvents(
				GpioEvent{Name: ti50.GpioTi50EcRstL, Edge: GpioEdgeFalling, TimestampUS: 1000},
				GpioEvent{Name: ti50.GpioTi50ResetL, Edge: GpioEdgeRising, TimestampUS: 3000},
				GpioEvent{Name: ti50.GpioTi50EcRstL, Edge: GpioEdgeRising, TimestampUS: 11000},
				GpioEvent{Name: ti50.GpioTi50ResetL, Edge: GpioEdgeFalling, TimestampUS: 15000},
			),
			gpio: ti50.GpioTi50EcRstL,
			edge: GpioEdgeFalling,
			want: 10 * time.Millisecond,
		},
		{
			name: "error_no_matching_start_edge",
			events: newGpioEvents(
				GpioEvent{Name: ti50.GpioTi50EcRstL, Edge: GpioEdgeRising, TimestampUS: 1000},
			),
			gpio:    ti50.GpioTi50EcRstL,
			edge:    GpioEdgeFalling,
			wantErr: true,
		},
		{
			name: "error_no_event_after_last_start",
			events: newGpioEvents(
				GpioEvent{Name: ti50.GpioTi50EcRstL, Edge: GpioEdgeFalling, TimestampUS: 1000},
				GpioEvent{Name: ti50.GpioTi50EcRstL, Edge: GpioEdgeRising, TimestampUS: 11000},
				GpioEvent{Name: ti50.GpioTi50EcRstL, Edge: GpioEdgeFalling, TimestampUS: 20000},
			),
			gpio:    ti50.GpioTi50EcRstL,
			edge:    GpioEdgeFalling,
			wantErr: true,
		},
		{
			name: "error_missing_gpio",
			events: newGpioEvents(
				GpioEvent{Name: ti50.GpioTi50ResetL, Edge: GpioEdgeFalling, TimestampUS: 1000},
				GpioEvent{Name: ti50.GpioTi50ResetL, Edge: GpioEdgeRising, TimestampUS: 2000},
			),
			gpio:    ti50.GpioTi50EcRstL,
			edge:    GpioEdgeFalling,
			wantErr: true,
		},
		{
			name:    "error_empty_events",
			events:  GpioEvents{},
			gpio:    ti50.GpioTi50EcRstL,
			edge:    GpioEdgeFalling,
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tc.events.FindLastPulseDuration(tc.gpio, tc.edge)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("FindLastPulseDuration(%s, %s) = %v, nil; want error", tc.gpio, tc.edge, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("FindLastPulseDuration(%s, %s) unexpected error: %v", tc.gpio, tc.edge, err)
			}
			if got != tc.want {
				t.Fatalf("FindLastPulseDuration(%s, %s) = %v, want %v", tc.gpio, tc.edge, got, tc.want)
			}
		})
	}
}
