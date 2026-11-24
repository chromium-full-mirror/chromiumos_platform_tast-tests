// Copyright 2021 The ChromiumOS Authors
// Use of this source code is governed by a BSD-style license that can be
// found in the LICENSE file.

package audio

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"go.chromium.org/tast-tests/cros/common/perf"
	"go.chromium.org/tast-tests/cros/common/testexec"
	"go.chromium.org/tast-tests/cros/local/chrome"
	"go.chromium.org/tast-tests/cros/local/crosconfig"

	"go.chromium.org/tast/core/ctxutil"
	"go.chromium.org/tast/core/errors"
	"go.chromium.org/tast/core/testing"
	"golang.org/x/exp/slices"
)

type schedPolicy int

const (
	// rrSched uses rr as the scheduler.
	rrSched schedPolicy = iota
	// otherSched uses other(normal) as the scheduler.
	otherSched
)

type affinity string

const (
	// defaultAff will use all the processors in round-robin order.
	defaultAff affinity = "default"
	// smallCore will run all the threads on a single small core.
	smallCore affinity = "small_core"
	// bigCore will run all the threads on a single big core.
	bigCore affinity = "big_core"
	// noCPU0 will use all the processors except cpu 0.
	noCPU0 affinity = "no_cpu_0"
)

type rpsMode string

const (
	// rpsOff leaves kernel default RPS settings unchanged.
	rpsOff rpsMode = ""
	// rpsBigCore steers eth* RX packet processing onto non-efficient (big) CPUs.
	rpsBigCore rpsMode = "big_core"
)

type schedConfig struct {
	Policy   schedPolicy // the schedule policy.
	Priority int         // Priority of the process. If `Policy` is real time, `Priority` is real time priority. If `Policy` is CFS, `Priority` specify the nice value.
}

// cyclicTestParameters contains all the data needed to run a single test iteration.
type cyclicTestParameters struct {
	Config                 schedConfig   // The schedule config of the cyclictest.
	Threads                int           // Number of threads.
	Interval               time.Duration // Interval time.
	Loops                  int           // Number of times.
	Affinity               affinity      // Run cyclictest threads on which sets of processors.
	MaxLatencyThreshold    time.Duration // Max latency threshold.
	MaxLatencyThresholdCBX time.Duration // Max latency threshold for Chromebook Plus devices. If this is not given, the threshold will default to MaxLatencyThreshold
	StressConfig           *schedConfig  // The schedule config of the stress process. if `StressConfig` is nil, no stress process will be run.
	ShouldFail             bool          // Whether the test should fail based on the threshold. This should only be true for tests that simulate actual CRAS specs to prevent noise.
	UI                     bool          // Test with UI running or not.
	Tracer                 bool          // Test with ftrace running or not.
	RPS                    rpsMode       // Receive Packet Steering (RPS) CPU map mode.
}

const (
	// crasPrioriy indicates the rt-priority of cras.
	crasPriority = 12
	// crasClientPriority indicates the rt-priority of cras client.
	crasClientPriority = 10
	// defaultStressPriority indicates the default rt-priority of stress threads.
	defaultStressPriority = 8
	// defaultInterval is the default interval used in cyclictest.
	defaultInterval = 10000 * time.Microsecond
	// defaultLoops is the default number of loops tested in cyclictest.
	defaultLoops = 60000
	// defaultMaxLatencyThreshold is the default max latency threshold allowed in cyclictest.
	defaultMaxLatencyThreshold = 5000 * time.Microsecond
	// defaultMaxLatencyThresholdCBX is the default max latency threshold allowed in cyclictest for Chromebook Plus devices
	defaultMaxLatencyThresholdCBX = 3000 * time.Microsecond
	// defaultStressWorker is the number of workers spawned in the stress test.
	defaultStressWorker = 4
)

// TODO(b/297967956): Remove devices when latencies are stable
var cyclicBenchUnstableModels = []string{
	// asurada
	"hayato", "spherion",
	// scarlet
	"dru",
	// hana(b/363946752)
	"hana",
	// taniks(b/346722131),
	"taniks",
	// brask(b/358316489),
	"aurash", "bujia", "gladios", "kinox", "kuldax", "lisbon", "moli",
	// elm(b/428662054)
	"elm",
	// corsola(b/423801869)
	"chinchou", "chinchou360", "keldeo", "kyogre", "ponyta", "ponyta360", "rusty", "skitty", "squirtle", "steelix", "tentacruel", "veluza", "voltorb",
	// staryu(b/423801869)
	"starmie", "wugtrio", "wyrdeer",
	// cherry(b/564386282)
	"dojo", "tomato",
}

func init() {
	testing.AddTest(&testing.Test{
		Func:         CyclicBench,
		Desc:         "Benchmarks for scheduling latency with cyclictest binary",
		Contacts:     []string{"lt-audio-tests@google.com", "eddyhsu@chromium.org", "cychiang@chromium.org"},
		BugComponent: "b:776546",
		Data:         []string{"perfetto_trace.txtpb"},
		SoftwareDeps: []string{"cras", "chrome"},
		Params: []testing.Param{
			{
				Name:      "rr12_1thread_10ms",
				ExtraAttr: []string{"group:crosbolt", "crosbolt_perbuild"},
				Timeout:   15 * time.Minute,
				Val: cyclicTestParameters{
					Config: schedConfig{
						Policy:   rrSched,
						Priority: crasPriority,
					},
					Threads:                1,
					Interval:               defaultInterval,
					Loops:                  defaultLoops,
					Affinity:               defaultAff,
					MaxLatencyThreshold:    defaultMaxLatencyThreshold,
					MaxLatencyThresholdCBX: defaultMaxLatencyThresholdCBX,
					StressConfig:           nil,
					ShouldFail:             true,
					UI:                     true,
				},
			},
			{
				Name:      "rr12_1thread_10ms_with_tracer",
				ExtraAttr: []string{"group:crosbolt", "crosbolt_perbuild"},
				Timeout:   15 * time.Minute,
				Val: cyclicTestParameters{
					Config: schedConfig{
						Policy:   rrSched,
						Priority: crasPriority,
					},
					Threads:                1,
					Interval:               defaultInterval,
					Loops:                  defaultLoops,
					Affinity:               defaultAff,
					MaxLatencyThreshold:    defaultMaxLatencyThreshold,
					MaxLatencyThresholdCBX: defaultMaxLatencyThresholdCBX,
					StressConfig:           nil,
					ShouldFail:             false,
					UI:                     true,
					Tracer:                 true,
				},
			},
			{
				Name:      "rr12_1thread_10ms_ui_stopped",
				Fixture:   "uiStopped",
				ExtraAttr: []string{"group:crosbolt", "crosbolt_perbuild"},
				Timeout:   15 * time.Minute,
				Val: cyclicTestParameters{
					Config: schedConfig{
						Policy:   rrSched,
						Priority: crasPriority,
					},
					Threads:                1,
					Interval:               defaultInterval,
					Loops:                  defaultLoops,
					Affinity:               defaultAff,
					MaxLatencyThreshold:    defaultMaxLatencyThreshold,
					MaxLatencyThresholdCBX: defaultMaxLatencyThresholdCBX,
					StressConfig:           nil,
					ShouldFail:             true,
					UI:                     false,
				},
			},
			{
				Name:      "rr12_1thread_10ms_ui_stopped_with_tracer",
				Fixture:   "uiStopped",
				ExtraAttr: []string{"group:crosbolt", "crosbolt_perbuild"},
				Timeout:   15 * time.Minute,
				Val: cyclicTestParameters{
					Config: schedConfig{
						Policy:   rrSched,
						Priority: crasPriority,
					},
					Threads:                1,
					Interval:               defaultInterval,
					Loops:                  defaultLoops,
					Affinity:               defaultAff,
					MaxLatencyThreshold:    defaultMaxLatencyThreshold,
					MaxLatencyThresholdCBX: defaultMaxLatencyThresholdCBX,
					StressConfig:           nil,
					ShouldFail:             false,
					UI:                     false,
					Tracer:                 true,
				},
			},
			{
				Name:    "rr12_1thread_10ms_double_loop_count",
				Timeout: 150 * time.Minute,
				Val: cyclicTestParameters{
					Config: schedConfig{
						Policy:   rrSched,
						Priority: crasPriority,
					},
					Threads:             1,
					Interval:            defaultInterval,
					Loops:               defaultLoops * 10, // The pass rate is 0.6, we need to run 10X to make the pass rate < 0.01
					Affinity:            defaultAff,
					MaxLatencyThreshold: defaultMaxLatencyThreshold,
					StressConfig:        nil,
					ShouldFail:          true,
					UI:                  true,
					Tracer:              true,
				},
			},
			{
				Name:      "rr10_1thread_10ms",
				ExtraAttr: []string{"group:crosbolt", "crosbolt_perbuild"},
				Timeout:   15 * time.Minute,
				Val: cyclicTestParameters{
					Config: schedConfig{
						Policy:   rrSched,
						Priority: crasClientPriority,
					},
					Threads:             1,
					Interval:            defaultInterval,
					Loops:               defaultLoops,
					Affinity:            defaultAff,
					MaxLatencyThreshold: defaultMaxLatencyThreshold,
					StressConfig:        nil,
					UI:                  true,
				},
			},
			{
				Name:      "rr12_4thread_10ms",
				ExtraAttr: []string{"group:crosbolt", "crosbolt_perbuild"},
				Timeout:   15 * time.Minute,
				Val: cyclicTestParameters{
					Config: schedConfig{
						Policy:   rrSched,
						Priority: crasPriority,
					},
					Threads:             4,
					Interval:            defaultInterval,
					Loops:               defaultLoops,
					Affinity:            defaultAff,
					MaxLatencyThreshold: defaultMaxLatencyThreshold,
					StressConfig:        nil,
					UI:                  true,
				},
			},
			{
				Name:      "rr10_4thread_10ms",
				ExtraAttr: []string{"group:crosbolt", "crosbolt_perbuild"},
				Timeout:   15 * time.Minute,
				Val: cyclicTestParameters{
					Config: schedConfig{
						Policy:   rrSched,
						Priority: crasClientPriority,
					},
					Threads:             4,
					Interval:            defaultInterval,
					Loops:               defaultLoops,
					Affinity:            defaultAff,
					MaxLatencyThreshold: defaultMaxLatencyThreshold,
					StressConfig:        nil,
					UI:                  true,
				},
			},
			{
				Name:      "rr12_1thread_10ms_stress_rr8_4workers",
				ExtraAttr: []string{"group:crosbolt", "crosbolt_perbuild"},
				Timeout:   15 * time.Minute,
				Val: cyclicTestParameters{
					Config: schedConfig{
						Policy:   rrSched,
						Priority: crasPriority,
					},
					Threads:  1,
					Interval: defaultInterval,
					// Use 6000 loops to prevent crash. See b/314889993
					Loops:               6000,
					Affinity:            defaultAff,
					MaxLatencyThreshold: defaultMaxLatencyThreshold,
					StressConfig: &schedConfig{
						Policy:   rrSched,
						Priority: defaultStressPriority,
					},
					UI: true,
				},
			},
			{
				Name:      "rr12_1thread_10ms_stress_nice_p0_4workers",
				ExtraAttr: []string{"group:crosbolt", "crosbolt_perbuild"},
				Timeout:   15 * time.Minute,
				Val: cyclicTestParameters{
					Config: schedConfig{
						Policy:   rrSched,
						Priority: crasPriority,
					},
					Threads:  1,
					Interval: defaultInterval,
					// Use 6000 loops to prevent crash. See b/322308493
					Loops:               6000,
					Affinity:            defaultAff,
					MaxLatencyThreshold: defaultMaxLatencyThreshold,
					StressConfig: &schedConfig{
						Policy:   otherSched,
						Priority: 0,
					},
					UI: true,
				},
			},
			{
				Name:      "nice_p0_1thread_10ms",
				ExtraAttr: []string{"group:crosbolt", "crosbolt_perbuild"},
				Timeout:   15 * time.Minute,
				Val: cyclicTestParameters{
					Config: schedConfig{
						Policy:   otherSched,
						Priority: 0,
					},
					Threads:             1,
					Interval:            defaultInterval,
					Loops:               defaultLoops,
					Affinity:            defaultAff,
					MaxLatencyThreshold: 10000 * time.Microsecond,
					StressConfig:        nil,
					UI:                  true,
				},
			},
			{
				Name:      "nice_n20_1thread_10ms",
				ExtraAttr: []string{"group:crosbolt", "crosbolt_perbuild"},
				Timeout:   15 * time.Minute,
				Val: cyclicTestParameters{
					Config: schedConfig{
						Policy:   otherSched,
						Priority: -20,
					},
					Threads:             1,
					Interval:            defaultInterval,
					Loops:               defaultLoops,
					Affinity:            defaultAff,
					MaxLatencyThreshold: 5000 * time.Microsecond,
					StressConfig:        nil,
					UI:                  true,
				},
			},
			{
				Name:      "nice_p19_1thread_10ms",
				ExtraAttr: []string{"group:crosbolt", "crosbolt_perbuild"},
				Timeout:   15 * time.Minute,
				Val: cyclicTestParameters{
					Config: schedConfig{
						Policy:   otherSched,
						Priority: 19,
					},
					Threads:             1,
					Interval:            defaultInterval,
					Loops:               defaultLoops,
					Affinity:            defaultAff,
					MaxLatencyThreshold: 20000 * time.Microsecond,
					StressConfig:        nil,
					UI:                  true,
				},
			},
			{
				Name:      "nice_p0_1thread_10ms_stress_nice_p0_4workers",
				ExtraAttr: []string{"group:crosbolt", "crosbolt_perbuild"},
				Timeout:   15 * time.Minute,
				Val: cyclicTestParameters{
					Config: schedConfig{
						Policy:   otherSched,
						Priority: 0,
					},
					Threads:  1,
					Interval: defaultInterval,
					// Use 6000 loops to prevent crash. See b/322308493
					Loops:               6000,
					Affinity:            defaultAff,
					MaxLatencyThreshold: 10000 * time.Microsecond,
					StressConfig: &schedConfig{
						Policy:   otherSched,
						Priority: 0,
					},
					UI: true,
				},
			},
			{
				Name:    "rr12_1thread_10ms_small_core",
				Timeout: 15 * time.Minute,
				Val: cyclicTestParameters{
					Config: schedConfig{
						Policy:   rrSched,
						Priority: crasPriority,
					},
					Threads:             1,
					Interval:            defaultInterval,
					Loops:               defaultLoops,
					Affinity:            smallCore,
					MaxLatencyThreshold: defaultMaxLatencyThreshold,
					StressConfig:        nil,
					UI:                  true,
				},
				ExtraSoftwareDeps: []string{"cpu_heterogeneous"},
			},
			{
				Name:      "rr12_1thread_10ms_big_core",
				ExtraAttr: []string{"group:crosbolt", "crosbolt_perbuild"},
				Timeout:   15 * time.Minute,
				Val: cyclicTestParameters{
					Config: schedConfig{
						Policy:   rrSched,
						Priority: crasPriority,
					},
					Threads:             1,
					Interval:            defaultInterval,
					Loops:               defaultLoops,
					Affinity:            bigCore,
					MaxLatencyThreshold: defaultMaxLatencyThreshold,
					StressConfig:        nil,
					UI:                  true,
				},
				ExtraSoftwareDeps: []string{"cpu_heterogeneous"},
			},
			{
				Name:      "rr12_1thread_10ms_no_cpu_0",
				ExtraAttr: []string{"group:crosbolt", "crosbolt_perbuild"},
				Timeout:   15 * time.Minute,
				Val: cyclicTestParameters{
					Config: schedConfig{
						Policy:   rrSched,
						Priority: crasPriority,
					},
					Threads:             1,
					Interval:            defaultInterval,
					Loops:               defaultLoops,
					Affinity:            noCPU0,
					MaxLatencyThreshold: defaultMaxLatencyThreshold,
					StressConfig:        nil,
					UI:                  true,
				},
			},
			{
				Name:      "rr12_1thread_10ms_rps_big_core",
				ExtraAttr: []string{"group:crosbolt", "crosbolt_perbuild"},
				Timeout:   15 * time.Minute,
				Val: cyclicTestParameters{
					Config: schedConfig{
						Policy:   rrSched,
						Priority: crasPriority,
					},
					Threads:                1,
					Interval:               defaultInterval,
					Loops:                  defaultLoops,
					Affinity:               defaultAff,
					MaxLatencyThreshold:    defaultMaxLatencyThreshold,
					MaxLatencyThresholdCBX: defaultMaxLatencyThresholdCBX,
					StressConfig:           nil,
					UI:                     true,
					RPS:                    rpsBigCore,
				},
			},
		},
	})
}

func (s schedPolicy) String() string {
	return []string{"rr", "other"}[s]
}

// cpuConfigEntry holds a single CPU config entry.
type cpuConfigEntry struct {
	path  string
	value string
}

const (
	resourcedAllCPUsPath       = "/sys/fs/cgroup/cpuset/resourced/all/cpus"
	resourcedEfficientCPUsPath = "/sys/fs/cgroup/cpuset/resourced/efficient/cpus"
)

// readCPUSet parses a kernel cpuset list file (e.g. "0-5,7") into a CPU ID set.
func readCPUSet(path string) (map[int]bool, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, errors.Wrapf(err, "failed to read %s", path)
	}
	cpus := make(map[int]bool)
	for _, part := range strings.Split(strings.TrimSpace(string(b)), ",") {
		if part == "" {
			continue
		}
		lowStr, highStr, isRange := strings.Cut(part, "-")
		low, err := strconv.Atoi(lowStr)
		if err != nil || low < 0 {
			return nil, errors.Errorf("invalid CPU %q in %s", part, path)
		}
		high := low
		if isRange {
			if high, err = strconv.Atoi(highStr); err != nil || high < low {
				return nil, errors.Errorf("invalid range %q in %s", part, path)
			}
		}
		for cpu := low; cpu <= high; cpu++ {
			cpus[cpu] = true
		}
	}
	return cpus, nil
}

// bigCoreRPSMask computes the comma-separated 32-bit hex cpumask for
// resourced's non-efficient CPUs (resourced/all minus resourced/efficient,
// which also reflects CPPC/ITMT boost tiers on x86_64), or "" if none exist.
func bigCoreRPSMask() (string, error) {
	allCPUs, err := readCPUSet(resourcedAllCPUsPath)
	if err != nil {
		return "", err
	}
	if len(allCPUs) == 0 {
		return "", errors.Errorf("empty cpuset in %s", resourcedAllCPUsPath)
	}
	effCPUs, err := readCPUSet(resourcedEfficientCPUsPath)
	if err != nil {
		return "", err
	}
	if len(effCPUs) == 0 {
		return "", errors.Errorf("empty cpuset in %s", resourcedEfficientCPUsPath)
	}

	maxCPU := -1
	for cpu := range allCPUs {
		if !effCPUs[cpu] && cpu > maxCPU {
			maxCPU = cpu
		}
	}
	if maxCPU < 0 {
		return "", nil
	}

	words := make([]uint32, maxCPU/32+1)
	for cpu := range allCPUs {
		if !effCPUs[cpu] {
			words[cpu/32] |= 1 << (cpu % 32)
		}
	}
	var b strings.Builder
	for i := len(words) - 1; i >= 0; i-- {
		if i == len(words)-1 {
			fmt.Fprintf(&b, "%x", words[i])
		} else {
			fmt.Fprintf(&b, ",%08x", words[i])
		}
	}
	return b.String(), nil
}

// enableRPS configures Receive Packet Steering (RPS) on eth* interfaces
// according to mode and returns a cleanup function that restores original
// values. A non-empty skipReason indicates the benchmark should be skipped
// (e.g. when resourced exposes no non-efficient CPUs or no eth* RX queues exist).
func enableRPS(ctx context.Context, mode rpsMode) (undo func() error, skipReason string, err error) {
	noop := func() error { return nil }
	var mask string
	switch mode {
	case rpsOff:
		return noop, "", nil
	case rpsBigCore:
		mask, err = bigCoreRPSMask()
		if err != nil {
			return nil, "", err
		}
		if mask == "" {
			return noop, fmt.Sprintf("no non-efficient CPUs in resourced cpusets for RPS mode %q", mode), nil
		}
	default:
		return nil, "", errors.Errorf("unsupported RPS mode %q", mode)
	}

	paths, err := filepath.Glob("/sys/class/net/eth[0-9]*/queues/rx-*/rps_cpus")
	if err != nil {
		return nil, "", errors.Wrap(err, "failed to glob eth* rps_cpus paths")
	}
	if len(paths) == 0 {
		return noop, "no eth* RX queues found for RPS configuration", nil
	}

	optimizedConfig := make([]cpuConfigEntry, 0, len(paths))
	for _, path := range paths {
		optimizedConfig = append(optimizedConfig, cpuConfigEntry{
			path:  path,
			value: mask,
		})
	}

	origConfig, err := applyConfig(ctx, optimizedConfig)
	undo = func() error {
		return restoreConfig(origConfig)
	}
	if err != nil {
		_ = undo()
		return nil, "", err
	}
	return undo, "", nil
}

// applyConfig writes each sysfs entry in order and returns the prior values in
// reverse order so restoreConfig can roll them back.
func applyConfig(ctx context.Context, configs []cpuConfigEntry) ([]cpuConfigEntry, error) {
	var origConfig []cpuConfigEntry
	for _, config := range configs {
		origValue, err := os.ReadFile(config.path)
		if err != nil {
			return origConfig, errors.Wrapf(err, "failed to read %s", config.path)
		}
		if err = os.WriteFile(config.path, []byte(config.value), 0644); err != nil {
			return origConfig, errors.Wrapf(err, "failed to write %s", config.path)
		}
		testing.ContextLogf(ctx, "Set %s to %q (was %q)", config.path, config.value, strings.TrimSpace(string(origValue)))
		e := cpuConfigEntry{config.path, string(origValue)}
		origConfig = append([]cpuConfigEntry{e}, origConfig...)
	}
	return origConfig, nil
}

// restoreConfig best-effort writes back all saved sysfs entries, ignoring
// disappeared sysfs paths (e.g. unplugged USB NIC) and returning the first
// remaining error encountered.
func restoreConfig(origConfig []cpuConfigEntry) error {
	var firstErr error
	for _, config := range origConfig {
		err := os.WriteFile(config.path, []byte(config.value), 0644)
		if err != nil && !errors.Is(err, os.ErrNotExist) && firstErr == nil {
			firstErr = errors.Wrapf(err, "failed to restore %s", config.path)
		}
	}
	return firstErr
}

func CyclicBench(ctx context.Context, s *testing.State) {
	const tracingOverhead = 100 * time.Microsecond
	cleanupCtx := ctx
	ctx, cancel := ctxutil.Shorten(cleanupCtx, chrome.ResetTimeout)
	defer cancel()

	param := s.Param().(cyclicTestParameters)
	restoreRPS, skipReason, err := enableRPS(ctx, param.RPS)
	if err != nil {
		s.Fatal("Failed to enable RPS: ", err)
	}
	if skipReason != "" {
		s.Log("Skipping benchmark: ", skipReason)
		return
	}
	defer func() {
		if err := restoreRPS(); err != nil {
			s.Error("Failed to restore RPS to original values: ", err)
		}
	}()
	if param.UI {
		chrome, err := chrome.New(
			ctx,
			chrome.GuestLogin(),
		)
		if err != nil {
			s.Fatal("Failed to start Chrome: ", err)
		}
		defer chrome.Close(cleanupCtx)
	}

	// Check feature level to determine if device is Chromebook Plus devices
	// The latency threshold is tighter for Chromebook Plus devices
	cmd := testexec.CommandContext(ctx,
		"feature_explorer",
		"--feature_level",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		s.Fatal("Failed to get feature explorer output: ", err)
	}
	level, err := strconv.ParseInt(strings.TrimSpace(string(out)), 0, 64)
	if err != nil {
		s.Fatal("Failed to get feature level: ", err)
	}
	threshold := param.MaxLatencyThreshold
	if level != 0 && param.MaxLatencyThresholdCBX != 0 {

		threshold = param.MaxLatencyThresholdCBX
	}
	testing.ContextLog(ctx, "Max latency threshold: ", threshold)

	cmdStr := []string{"cyclic_bench.py",
		"--policy=" + param.Config.Policy.String(),
		"--priority=" + strconv.Itoa(param.Config.Priority),
		"--interval=" + strconv.Itoa(int(param.Interval/time.Microsecond)),
		"--threads=" + strconv.Itoa(param.Threads),
		"--loops=" + strconv.Itoa(param.Loops),
		"--affinity=" + string(param.Affinity),
		"--json",
	}
	if param.Tracer {
		cmdStr = append(cmdStr,
			fmt.Sprintf("--breaktrace=%d", int((threshold+tracingOverhead)/time.Microsecond)),
			"--tracemark")
	}
	if param.StressConfig != nil {
		cmdStr = append(cmdStr,
			"--stress_policy="+param.StressConfig.Policy.String(),
			"--stress_priority="+strconv.Itoa(param.StressConfig.Priority),
			"--workers="+strconv.Itoa(defaultStressWorker))
	}

	testing.ContextLog(ctx, "Sleep 60 seconds")
	//GoBigSleepLint: Wait for the system being stablized.
	testing.Sleep(ctx, 60*time.Second)

	if param.Tracer {
		testing.ContextLog(ctx, "Start trace-cmd")

		if err := testexec.CommandContext(ctx, "trace-cmd", "start", "-e", "all", "-R", "stacktrace", "-b", "1500", "-C", "local").Run(testexec.DumpLogOnError); err != nil {
			s.Error("Cannot run trace-cmd start: ", err)
		}
		defer func() {
			if err := testexec.CommandContext(cleanupCtx, "trace-cmd", "stop").Run(testexec.DumpLogOnError); err != nil {
				testing.ContextLog(cleanupCtx, "Failed to stop trace-cmd in cleanup: ", err)
			}
			if err := testexec.CommandContext(cleanupCtx, "trace-cmd", "reset", "-b", "1408").Run(testexec.DumpLogOnError); err != nil {
				testing.ContextLog(cleanupCtx, "Failed to reset trace-cmd in cleanup: ", err)
			}
		}()
	}

	testing.ContextLog(ctx, "Start to execute cyclic_bench.py")
	out, err = testexec.CommandContext(ctx, cmdStr[0], cmdStr[1:]...).Output(testexec.DumpLogOnError)
	if err != nil {
		s.Fatal("Failed to execute cyclic_bench.py: ", err)
	}

	if param.Tracer {
		testing.ContextLog(ctx, "Stop trace-cmd")
		if err := testexec.CommandContext(ctx, "trace-cmd", "stop").Run(testexec.DumpLogOnError); err != nil {
			s.Error("Cannot run trace-cmd stop: ", err)
		}
		filepath := filepath.Join(s.OutDir(), fmt.Sprintf("trace-cyclic-%d.dat", time.Now().Unix()))
		testing.ContextLog(ctx, "Start trace-cmd extract")
		traceExtractCmd := testexec.CommandContext(ctx, "trace-cmd", "extract", "-o", filepath)
		traceExtractCmd.Dir = "/tmp"
		if err := traceExtractCmd.Run(testexec.DumpLogOnError); err != nil {
			s.Fatal("Failed to execute trace-cmd extract: ", err)
		}
	}

	stats := struct {
		CyclicTestStat []struct {
			ThreadID float64 `json:"thread_id"`
			Min      float64 `json:"min"`
			Median   float64 `json:"median"`
			P99      float64 `json:"p99"`
			Max      float64 `json:"max"`
		} `json:"stats"`
	}{}

	if err := json.Unmarshal(out, &stats); err != nil {
		s.Error("Failed to parse result file: ", err)
	}

	p := perf.NewValues()
	for _, stat := range stats.CyclicTestStat {
		threadID := int(stat.ThreadID)
		name := "Thread_" + strconv.Itoa(threadID)
		minLatency := perf.Metric{
			Name:      name,
			Variant:   "min_latency",
			Unit:      "us",
			Direction: perf.SmallerIsBetter}
		p.Set(minLatency, stat.Min)
		medianLatency := perf.Metric{
			Name:      name,
			Variant:   "p50_latency",
			Unit:      "us",
			Direction: perf.SmallerIsBetter}
		p.Set(medianLatency, stat.Median)
		p99Latency := perf.Metric{
			Name:      name,
			Variant:   "p99_latency",
			Unit:      "us",
			Direction: perf.SmallerIsBetter}
		p.Set(p99Latency, stat.P99)
		maxLatency := perf.Metric{
			Name:      name,
			Variant:   "max_latency",
			Unit:      "us",
			Direction: perf.SmallerIsBetter}
		p.Set(maxLatency, stat.Max)

		model, err := crosconfig.Get(ctx, "/", "name")
		if err != nil {
			s.Error("Failed to read model from cros_config: ", err)
		}

		if stat.Max > float64(threshold/time.Microsecond) {
			if param.ShouldFail && !slices.Contains(cyclicBenchUnstableModels, model) {
				s.Error("Max latency exceeds threshold: ", stat.Max,
					"us > ", threshold)
			} else {
				s.Log("Max latency exceeds threshold: ", stat.Max,
					"us > ", threshold)
			}
		}
	}
	if err := p.Save(s.OutDir()); err != nil {
		s.Error("Failed saving perf data: ", err)
	}

}
