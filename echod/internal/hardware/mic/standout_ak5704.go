//go:build dot && cannoli && !churro

package mic

// akmLouderDB is how much higher an AK5704 board reads than a TLV320ADC5140 board at the same gain: Fire
// OS's mixer_paths.xml sets 4.875 dB on the one and 14 dB on the other (TECHO5's commit 2955eaa29). TECHO5
// lowers the AK5704's gain by it. Here only the nearest device's score takes it into account, so that the
// Echo Dot 5 hears as well as before.
const akmLouderDB = 9

func init() {
	boardLouderDB = func() float64 {
		if athenaRunning() == &cannoliAKMKernel {
			return akmLouderDB
		}
		return 0 // the TLV320ADC5140, as on the Dot 4
	}
}
