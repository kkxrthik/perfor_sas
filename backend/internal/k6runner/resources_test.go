package k6runner

import "testing"

func TestParseDockerStatsLine(t *testing.T) {
	tests := []struct {
		name     string
		line     string
		wantCPU  float64
		wantMem  uint64
		wantOkay bool
	}{
		{
			name:     "valid mib usage",
			line:     "14.25%|28.5MiB / 512MiB",
			wantCPU:  14.25,
			wantMem:  uint64(28.5 * 1024 * 1024),
			wantOkay: true,
		},
		{
			name:     "valid kib usage",
			line:     "0.50%|512KiB / 512MiB",
			wantCPU:  0.50,
			wantMem:  512 * 1024,
			wantOkay: true,
		},
		{
			name:     "valid gib and si mb",
			line:     "102.40%|1.5GB / 2GB",
			wantCPU:  102.40,
			wantMem:  1500000000,
			wantOkay: true,
		},
		{
			name:     "empty or unavailable stats",
			line:     "--|-- / --",
			wantOkay: false,
		},
		{
			name:     "malformed",
			line:     "invalid",
			wantOkay: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cpu, mem, ok := ParseDockerStatsLine(tc.line)
			if ok != tc.wantOkay {
				t.Fatalf("ok = %v, want %v", ok, tc.wantOkay)
			}
			if !ok {
				return
			}
			if cpu != tc.wantCPU {
				t.Fatalf("cpu = %v, want %v", cpu, tc.wantCPU)
			}
			if mem != tc.wantMem {
				t.Fatalf("mem = %d, want %d", mem, tc.wantMem)
			}
		})
	}
}
