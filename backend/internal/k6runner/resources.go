package k6runner

import (
	"strconv"
	"strings"
)

// WorkerResourceRecorder receives worker CPU and memory measurements during and after k6 execution.
type WorkerResourceRecorder interface {
	UpdateWorkerResources(mode, jobID string, cpuPercent float64, memoryBytes uint64)
	ClearWorkerResources(mode, jobID string)
	ObserveWorkerResourceUsage(mode string, cpuSeconds float64, peakMemoryBytes uint64)
}

// ParseDockerStatsLine parses `docker stats --no-stream --format "{{.CPUPerc}}|{{.MemUsage}}"` output.
func ParseDockerStatsLine(line string) (cpuPercent float64, memBytes uint64, ok bool) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return 0, 0, false
	}
	cpuPart, memPart, found := strings.Cut(trimmed, "|")
	if !found {
		return 0, 0, false
	}

	cpuStr := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(cpuPart), "%"))
	if cpuStr == "" || cpuStr == "--" {
		return 0, 0, false
	}
	parsedCPU, err := strconv.ParseFloat(cpuStr, 64)
	if err != nil || parsedCPU < 0 {
		return 0, 0, false
	}

	usedMemField := strings.TrimSpace(memPart)
	if beforeSlash, _, hasSlash := strings.Cut(usedMemField, "/"); hasSlash {
		usedMemField = strings.TrimSpace(beforeSlash)
	}
	parsedMem, ok := ParseByteSize(usedMemField)
	if !ok {
		return parsedCPU, 0, true
	}
	return parsedCPU, parsedMem, true
}

// ParseByteSize converts Docker stats memory strings (e.g. "24.5MiB", "512KiB", "100MB", "1024B") to bytes.
func ParseByteSize(raw string) (uint64, bool) {
	s := strings.TrimSpace(raw)
	if s == "" || s == "--" {
		return 0, false
	}

	splitIdx := 0
	for splitIdx < len(s) {
		c := s[splitIdx]
		if (c >= '0' && c <= '9') || c == '.' {
			splitIdx++
			continue
		}
		break
	}
	if splitIdx == 0 {
		return 0, false
	}

	val, err := strconv.ParseFloat(s[:splitIdx], 64)
	if err != nil || val < 0 {
		return 0, false
	}
	unit := strings.ToLower(strings.TrimSpace(s[splitIdx:]))
	var mult float64
	switch unit {
	case "", "b":
		mult = 1
	case "k", "kb":
		mult = 1000
	case "ki", "kib":
		mult = 1024
	case "m", "mb":
		mult = 1000 * 1000
	case "mi", "mib":
		mult = 1024 * 1024
	case "g", "gb":
		mult = 1000 * 1000 * 1000
	case "gi", "gib":
		mult = 1024 * 1024 * 1024
	case "t", "tb":
		mult = 1000 * 1000 * 1000 * 1000
	case "ti", "tib":
		mult = 1024 * 1024 * 1024 * 1024
	default:
		return 0, false
	}
	return uint64(val * mult), true
}
