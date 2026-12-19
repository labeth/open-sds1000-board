// Maintained by hand; the generator that once produced this file was removed.

// Package iface is the register interface of the register-drained acquisition
// fabric (schema sds1000cml-default v3): selectors, field masks/shifts and enum
// values, identity values, opcodes, DIAG window indices, the register tables
// for tooling, and the Go models of every drained word format (Model*). None
// of the nine FPGA images (fpga/README.md) implements it: their register map
// is sramcapture's. The engine's register-drained path and its offline fake
// fabric use these, and bus takes its CS1 write guard and the BURST drain from
// them — never hand-packed selectors or masks.
package iface

import "fmt"

// Identity. BuildID (schema + RTL source digest 0xfa3e1044) is read back through BUILDID_LO/HI;
// the app refuses (reloads) a fabric whose build-ID differs. build-ID = FNV-1a 64-bit over schema.Interface.Canonical() folded to 32 bits (hi32 XOR lo32); every structural schema change (selectors, access, fields, enums, stubs, opcodes, DIAG layout, geometry, identity values) moves it, Desc text does not.
const (
	Name                = "sds1000cml-default"
	Version      uint16 = 3
	BuildID      uint32 = 0x6af8705a
	BuildIDLo    uint16 = 0x705a
	BuildIDHi    uint16 = 0x6af8
	VersionMagic uint16 = 0x00a3 // value of VERSION
	FabricID     uint16 = 0xa2f1 // value of FABRIC_ID
	SelMask      uint16 = 0x7f   // selector bits the fabric decodes: decodes GPMC A1,A2,A3,A4,A5,A6,A7; selector bit(s) 7 ignored
	SelCount            = 128    // distinct selectors
	SelMaskV2    uint16 = 0x7c   // the v2 generation's mask; its registers keep those selectors
)

// Record geometry (06-TIERS §1.1, §1.3, §1.4): the record is Rows rows of RowCols words,
// drained row-major / column-minor; the stack delay line holds DlineRows rows and an
// accumulator cell is AccBits wide, so StackNMax records never overflow it.
const (
	RecDepth   = 20480
	AddrW      = 15
	PretrigMax = 20478
	RowCols    = 5
	Rows       = 4096
	DlineRows  = 512
	AccBits    = 18
	StackNMax  = 1024
)

// Selectors — pass unshifted; the bus driver applies the byte-address shift.
const (
	SelBurstAlias  uint16 = 0x00 // R pop: same as BURST (DMA/prefetch-engine friendly: the CS1 base address)
	SelClkStat     uint16 = 0x04 // R: clock status
	SelDiagIdx     uint16 = 0x08 // RW: index into the diagnostic window (DIAG_DATA)
	SelDiagData    uint16 = 0x0c // RW: the 16-bit diagnostic window selected by DIAG_IDX (layout per index in the DIAG window table)
	SelBuildidLo   uint16 = 0x10 // R: schema build-ID low word (the app checks it against iface.BuildID)
	SelBuildidHi   uint16 = 0x14 // R: schema build-ID high word
	SelVersion     uint16 = 0x18 // R: fabric self-check magic 0x00A3 (schema version 3)
	SelFabricID    uint16 = 0x1c // R: 0xA2F1 = the default image
	SelOpcode      uint16 = 0x20 // W strobe: capture opcode strobe: RESET / GO (arm or re-arm, only while RUN) / HALT / REWIND / STACK_CLEAR; any other value is ignored
	SelRun         uint16 = 0x24 // RW: run / mode control
	SelDecimLo     uint16 = 0x28 // RW: decimation factor D, low word (cap_tick once per D samples; the reduce unit's block length)
	SelDecimHi     uint16 = 0x2c // RW: decimation factor, high word
	SelPretrigLo   uint16 = 0x30 // RW: pre-trigger samples (words), low word (<= PRETRIG_MAX; IL5 modes use multiples of ROW_COLS)
	SelPretrigHi   uint16 = 0x34 // RW: pre-trigger samples, high word
	SelPosttrigLo  uint16 = 0x38 // RW: post-trigger samples (words), low word
	SelPosttrigHi  uint16 = 0x3c // RW: post-trigger samples, high word
	SelBurst       uint16 = 0x40 // R pop: pop-on-read record word w = ROW_COLS*row + col of the drain window (row-major, column-minor, time order in every mode); a pop on an empty source returns the last word and counts POP_MON.UNDERRUN
	SelBurstRemain uint16 = 0x44 // R: drain flow control
	SelStatusA     uint16 = 0x48 // R: acquisition status (level)
	SelTrigposLo   uint16 = 0x4c // R: trigger position, fractional word
	SelTrigposHi   uint16 = 0x50 // R: trigger position, index word
	SelFill        uint16 = 0x54 // R: fill count
	SelAcqCtrl     uint16 = 0x58 // RW: acquisition control (reset 0x7c00: encode off, all pairs enabled)
	SelTrigLevel   uint16 = 0x5c // RW: trigger level / comparator select
	SelSnoopSel    uint16 = 0x60 // R: last CS1 write, selector side
	SelSnoopData   uint16 = 0x64 // R: data word of the last CS1 write
	SelDiagCtrl    uint16 = 0x68 // RW: diagnostic output controls (reset 0x0102)
	SelSnapRemain  uint16 = 0x6c // R: snapshot drain flow control
	SelSnapPop     uint16 = 0x70 // R pop: snapshot word (pop-on-read; v3.0+: five words per delay-line row, SNAP_CTRL2)
	SelMiscRd      uint16 = 0x74 // R: miscellaneous pad readback
	SelEnvData     uint16 = 0x78 // R pop: reserved (the stack readout goes through BURST); reads 0
	SelDbg         uint16 = 0x7c // R: fabric FSM state for bring-up (layout per fpga/default/README.md)
	SelIlCtrl      uint16 = 0x25 // RW: interleave / test-source / reduce control; v2.2 implements TSRC on the dual-E1 datapath, the other fields read 0 (v3.0+)
	SelDecRecip    uint16 = 0x26 // RW stub: boxcar reciprocal: mean_Q8.8 = ((sum >> DEC_PRE) * RECIP) >> 8 (06-TIERS §1.5); v3.0+: reads 0 in v2.2
	SelDecPre      uint16 = 0x27 // RW stub: boxcar pre-shift; v3.0+: reads 0 in v2.2
	SelDrainStart  uint16 = 0x41 // RW: drain window start; latched at DONE and at OP_REWIND
	SelDrainLen    uint16 = 0x42 // RW: drain window length; latched with DRAIN_START
	SelDrainStat   uint16 = 0x43 // R: drain statistics — the pointer-delta ground truth for rung R1
	SelPopMon      uint16 = 0x45 // R: pop monitor
	SelStackN      uint16 = 0x46 // RW stub: stack batch size; v3.0+: reads 0 in v2.2
	SelStackCtrl   uint16 = 0x47 // RW stub: stack geometry, readout shift, holdoff; v3.0+: reads 0 in v2.2
	SelStackCnt    uint16 = 0x49 // R stub: stack progress; v3.0+: reads 0 in v2.2
	SelStackPre    uint16 = 0x4a // RW stub: stack window pre-trigger; v3.0+: reads 0 in v2.2
	SelStackLen    uint16 = 0x4b // RW stub: stack window length; v3.0+: reads 0 in v2.2
	SelStatusB     uint16 = 0x4d // R stub: tier status; v3.0+: reads 0 in v2.2
	SelEyeCtrl     uint16 = 0x4e // RW stub: eye monitor control; v3.0+: reads 0 in v2.2
	SelEyeCnt      uint16 = 0x4f // R stub: eye monitor count; v3.0+: reads 0 in v2.2
	SelDbg2        uint16 = 0x7d // R stub: phase-step engine debug; v3.0+: reads 0 in v2.2
)

// OPCODE opcodes (write the value to SelOpcode; any other value is ignored by the fabric).
const (
	OpReset      uint16 = 0x0000 // return to idle, clear the record
	OpGo         uint16 = 0x0001 // arm / re-arm (only while RUN.RUN=1); clears DRAIN_STAT and POP_MON
	OpHalt       uint16 = 0x0002 // freeze the record for drain (stack: end the batch with the partial count)
	OpRewind     uint16 = 0x0003 // drain pointer back to DRAIN_START with DRAIN_LEN re-latched, record untouched (the app's re-drain path)
	OpStackClear uint16 = 0x0004 // zero the stack accumulators and PHASE_CNT without re-arming; v3.0+ (stack, v3.1): ignored in v2.2
)

// Register fields: <Reg><Field>Mask / <Reg><Field>Shift.
const (
	ClkStatPllaLockMask      uint16 = 0x0001 // PLL A (M2 -> the 200 MHz encode/capture phases) locked
	ClkStatPllaLockShift            = 0
	ClkStatPllbLockMask      uint16 = 0x0002 // PLL B (bus clock) locked
	ClkStatPllbLockShift            = 1
	ClkStatRatioMask         uint16 = 0xfff0 // M2-vs-C2 ratio: M2 edges per 4096 C2 cycles, /16, saturating
	ClkStatRatioShift               = 4
	DiagIdxIdxMask           uint16 = 0x00ff // window index (see the DIAG window table)
	DiagIdxIdxShift                 = 0
	RunModeMask              uint16 = 0x0003 // 0=auto 1=norm
	RunModeShift                    = 0
	RunRunMask               uint16 = 0x0004 // 1=running (GO is accepted only while set)
	RunRunShift                     = 2
	RunStreamMask            uint16 = 0x0008 // 1=gapless ring: the record never finalizes, the drain chases the write pointer
	RunStreamShift                  = 3
	RunChmodeMask            uint16 = 0x0030 // 0=dual 20480x2, 1=CH1 only 40960, 2=CH2 only 40960
	RunChmodeShift                  = 4
	RunStackMask             uint16 = 0x0040 // stack (accumulate) enable: one batch of STACK_N records per GO, readout through BURST (06-TIERS §1.4); v3.0+ (stack, v3.1): reads 0 in v2.2
	RunStackShift                   = 6
	RunReduceMask            uint16 = 0x0080 // reduce unit on (IL_CTRL.REDUCE_MODE; mode 0 with REDUCE=1 is RAW) (06-TIERS §1.5); v3.0+ (reduce, v3.2): reads 0 in v2.2
	RunReduceShift                  = 7
	BurstCh1Mask             uint16 = 0xff00 // CH1 sample (dual mode) or the first of two consecutive samples (single-channel mode); stack readout: (sum >> STACK_CTRL.SHIFT)[15:8]
	BurstCh1Shift                   = 8
	BurstCh2Mask             uint16 = 0x00ff // CH2 sample (dual mode) or the second consecutive sample (single-channel mode); stack readout: (sum >> STACK_CTRL.SHIFT)[7:0]
	BurstCh2Shift                   = 0
	BurstRemainReadyMask     uint16 = 0x8000 // 1=a record (or a stack batch) is available for drain
	BurstRemainReadyShift           = 15
	BurstRemainRemainMask    uint16 = 0x7fff // words remaining to pop through BURST within the drain window (stream: words available)
	BurstRemainRemainShift          = 0
	StatusAValidMask         uint16 = 0x0001 // a coherent record is present
	StatusAValidShift               = 0
	StatusATrigMask          uint16 = 0x0002 // a trigger was accepted this record
	StatusATrigShift                = 1
	StatusADoneMask          uint16 = 0x0004 // post-trigger record complete (stack: the batch is complete, mirrors STATUS_B.STACK_DONE)
	StatusADoneShift                = 2
	StatusAOverflowMask      uint16 = 0x0008 // stream ring overflowed (drain fell behind); sticky until GO
	StatusAOverflowShift            = 3
	StatusAArmedMask         uint16 = 0x0010 // armed, waiting for a trigger
	StatusAArmedShift               = 4
	TrigposLoFracMask        uint16 = 0xffff // sub-sample trigger position, Q16 fraction (stack: the top log2 F bits select the phase bin)
	TrigposLoFracShift              = 0
	TrigposHiIdxMask         uint16 = 0x7fff // record index (word) of the trigger sample (ADDR_W bits); as built bit 15 = trig_half in single-channel mode
	TrigposHiIdxShift               = 0
	FillCountMask            uint16 = 0xffff // low 16 bits of wrote_count (stream: the live write pointer)
	FillCountShift                  = 0
	AcqCtrlEncEnMask         uint16 = 0x0001 // encode clock enable (all five pairs; 0 = converters static)
	AcqCtrlEncEnShift               = 0
	AcqCtrlEncRateMask       uint16 = 0x0006 // encode rate: 0=12.5 MHz 1=50 MHz 2=100 MHz (IL5-100) 3=200 MHz (IL5-200)
	AcqCtrlEncRateShift             = 1
	AcqCtrlIlEnMask          uint16 = 0x0008 // interleave enable; v2.2: stored, no effect on the dual-E1 datapath; v3.0+: a read-only mirror of IL_CTRL.IL_EN
	AcqCtrlIlEnShift                = 3
	AcqCtrlTrigHystMask      uint16 = 0x00f0 // software trigger hysteresis in sample codes (0..15) around TRIG_LEVEL
	AcqCtrlTrigHystShift            = 4
	AcqCtrlTrigSrcMask       uint16 = 0x0100 // trigger source: 0=CH1 1=CH2
	AcqCtrlTrigSrcShift             = 8
	AcqCtrlTrigSlopeMask     uint16 = 0x0200 // trigger slope: 0=rising 1=falling
	AcqCtrlTrigSlopeShift           = 9
	AcqCtrlPairEnMask        uint16 = 0x7c00 // per-pair encode enable E1..E5 (bit 10 = E1); ANDed with ENC_EN (freeze probe)
	AcqCtrlPairEnShift              = 10
	TrigLevelLevelMask       uint16 = 0x00ff // trigger level in sample codes
	TrigLevelLevelShift             = 0
	TrigLevelHwSelMask       uint16 = 0x0100 // 1=use the A12 hardware comparator instead of the software compare
	TrigLevelHwSelShift             = 8
	SnoopSelSelMask          uint16 = 0x007f // the full 7-bit selector (A7..A1) of the last CS1 write
	SnoopSelSelShift                = 0
	SnoopSelA2Mask           uint16 = 0x0080 // A2 pad (= GPMC A2 = SEL[1]) level sampled at that write
	SnoopSelA2Shift                 = 7
	SnoopSelB1Mask           uint16 = 0x0100 // B1 pad (= GPMC A1 = SEL[0]) level sampled at that write
	SnoopSelB1Shift                 = 8
	SnoopSelCountMask        uint16 = 0xfe00 // CS1 write counter (wraps)
	SnoopSelCountShift              = 9
	DiagCtrlD2Mask           uint16 = 0x0001 // D2 (nCSO) level; reset 0 (vendor idle posture)
	DiagCtrlD2Shift                 = 0
	DiagCtrlK2EnMask         uint16 = 0x0002 // K2 50 MHz clock forward enable; reset 1
	DiagCtrlK2EnShift               = 1
	DiagCtrlBusDrvEnMask     uint16 = 0x0004 // 27-ball bus drive master enable (ANDs every DIAG BUS_OE bit); reset 0
	DiagCtrlBusDrvEnShift           = 2
	DiagCtrlF2SelMask        uint16 = 0x0018 // F2 output: 0 = 0 (reset), 1 = 1; codes 2 (clk50) and 3 (clk100) are RETIRED and decode as 0 — they were the only free-running clock sources on an SRAM-clock candidate in the image, reachable from one 16-bit write, and every edge on F2/J2 now goes through the counted emitter (DIAG SRCLK_*)
	DiagCtrlF2SelShift              = 3
	DiagCtrlJ2SelMask        uint16 = 0x0060 // J2 output: 0 = 0 (reset), 1 = 1; codes 2 and 3 RETIRED, see F2_SEL
	DiagCtrlJ2SelShift              = 5
	DiagCtrlA11Mask          uint16 = 0x0080 // A11 output level; reset 0
	DiagCtrlA11Shift                = 7
	DiagCtrlF1Mask           uint16 = 0x0100 // F1 output level; reset 1
	DiagCtrlF1Shift                 = 8
	DiagCtrlG1Mask           uint16 = 0x0200 // G1 output level; reset 0
	DiagCtrlG1Shift                 = 9
	DiagCtrlG2Mask           uint16 = 0x0400 // G2 output level; reset 0
	DiagCtrlG2Shift                 = 10
	DiagCtrlK1Mask           uint16 = 0x0800 // K1 output level; reset 0
	DiagCtrlK1Shift                 = 11
	DiagCtrlLaneGateRstMask  uint16 = 0x1000 // reset the lane ever-1/ever-0 flags (LANE_LVL)
	DiagCtrlLaneGateRstShift        = 12
	DiagCtrlSnapClkMask      uint16 = 0x6000 // snapshot clock select (v2.2: the 2048x16 snapshot RAM; retired in v3.0 with the snapshot on the delay line, reads 0 from then)
	DiagCtrlSnapClkShift            = 13
	DiagCtrlSnapArmMask      uint16 = 0x8000 // arm the snapshot
	DiagCtrlSnapArmShift            = 15
	SnapRemainReadyMask      uint16 = 0x8000 // 1=snapshot complete
	SnapRemainReadyShift            = 15
	SnapRemainRemainMask     uint16 = 0x7fff // snapshot words remaining to pop
	SnapRemainRemainShift           = 0
	MiscRdP6Mask             uint16 = 0x0001 // P6 input (mirrors D2 through the MAX V)
	MiscRdP6Shift                   = 0
	MiscRdF3Mask             uint16 = 0x0002 // F3 input level
	MiscRdF3Shift                   = 1
	MiscRdF5Mask             uint16 = 0x0004 // F5 input level
	MiscRdF5Shift                   = 2
	MiscRdG5Mask             uint16 = 0x0008 // G5 input level
	MiscRdG5Shift                   = 3
	MiscRdD3Mask             uint16 = 0x0010 // D3 input level
	MiscRdD3Shift                   = 4
	MiscRdF7Mask             uint16 = 0x0020 // F7 input level
	MiscRdF7Shift                   = 5
	MiscRdA2Mask             uint16 = 0x0040 // A2 input level (GPMC A2)
	MiscRdA2Shift                   = 6
	MiscRdB1Mask             uint16 = 0x0080 // B1 input level (GPMC A1)
	MiscRdB1Shift                   = 7
	MiscRdD1Mask             uint16 = 0x0100 // D1 input level
	MiscRdD1Shift                   = 8
	MiscRdG2Mask             uint16 = 0x0200 // the G2 level DIAG_CTRL asks for (G2 is a DDIO output, so the pad itself cannot be read back; equal to the pad whenever BUSGEN_AUX.G2 is 0)
	MiscRdG2Shift                   = 9
	MiscRdB10Mask            uint16 = 0x0400 // B10 (nWE) level
	MiscRdB10Shift                  = 10
	MiscRdE6Mask             uint16 = 0x0800 // E6 (nOE) level
	MiscRdE6Shift                   = 11
	IlCtrlIlEnMask           uint16 = 0x0001 // interleave on (needs ENC_RATE = 2 + IL_RATE, else STATUS_B.IL_ACTIVE = 0); v3.0+: reads 0 in v2.2
	IlCtrlIlEnShift                 = 0
	IlCtrlCalEnMask          uint16 = 0x0002 // fabric per-core offset/gain (CAL_OFF/CAL_GAIN) on; v3.0+: reads 0 in v2.2
	IlCtrlCalEnShift                = 1
	IlCtrlTsrcMask           uint16 = 0x000c // test source substituted for the record word at the writer input: 0 ADC, 1 RAMP (word = k & 0xffff, +1 per word), 2 COLTAG ({col, row[7:0]} = {k mod ROW_COLS, (k / ROW_COLS) & 0xff}), 3 GLITCH (0xffff when k mod 512 == 0, else 0x0000); k = the writer's word index since GO (wraps with the ring in stream mode); the iface Go models (ModelTsrc) are the reference
	IlCtrlTsrcShift                 = 2
	IlCtrlReduceModeMask     uint16 = 0x0070 // reduce unit mode (RUN.REDUCE): 0 RAW, 1 DECIM pick, 2 PEAK {min,max}, 3 BOXCAR8, 4 BOXCAR16 (06-TIERS §1.5); v3.0+: reads 0 in v2.2
	IlCtrlReduceModeShift           = 4
	IlCtrlIlRateMask         uint16 = 0x0080 // rate tier: 0 = IL5-100 (100 MHz encode, 2 ns, one row per two c0 cycles, column order E1,E3,E5,E2,E4; the reset value), 1 = IL5-200 (200 MHz, 1 ns, one row per cycle, column order E1..E5); v3.0+: reads 0 in v2.2
	IlCtrlIlRateShift               = 7
	IlCtrlDivPhMask          uint16 = 0x1f00 // per-pair divider start phase for IL5-100: bit 8+k = pair E(k+1) one c_k cycle (5 ns) later; reset 0x0A00 (E2, E4) = the 2 ns lattice; ignored at IL5-200; change only with ENC_EN = 0; v3.0+: reads 0 in v2.2
	IlCtrlDivPhShift                = 8
	DecRecipRecipMask        uint16 = 0xffff // round(2^(16+DEC_PRE) / D), D = 2..65536 (iface.BoxcarParams; equals the design's round(2^16 / (D >> DEC_PRE)) wherever that is exact)
	DecRecipRecipShift              = 0
	DecPrePreMask            uint16 = 0x001f // max(0, ceil(log2 D) - 8)
	DecPrePreShift                  = 0
	DrainStartIdxMask        uint16 = 0x7fff // first logical word of the drain window (0 = the record start)
	DrainStartIdxShift              = 0
	DrainLenLenMask          uint16 = 0xffff // words to drain (0 = to the record end / the full stack readout)
	DrainLenLenShift                = 0
	DrainStatPopsMask        uint16 = 0xffff // BURST/BURST_ALIAS pops since GO / REWIND (wraps)
	DrainStatPopsShift              = 0
	PopMonMinGapMask         uint16 = 0x00ff // shortest nOE-rise-to-nOE-rise gap between two pops, in clk cycles, since GO (saturating at 255)
	PopMonMinGapShift               = 0
	PopMonUnderrunMask       uint16 = 0xff00 // pops that found no word (the last word was returned), since GO (sticky, saturating at 255)
	PopMonUnderrunShift             = 8
	StackNNMask              uint16 = 0x07ff // records per batch 1..STACK_N_MAX (0 = STACK_N_MAX)
	StackNNShift                    = 0
	StackCtrlPhaseBinsMask   uint16 = 0x0003 // log2 F: phase bins per sample, F in {1,2,4,8}; bins per channel = REC_DEPTH/2/F
	StackCtrlPhaseBinsShift         = 0
	StackCtrlShiftMask       uint16 = 0x000c // readout shift: word = (sum >> SHIFT)[15:0]; 0/1/2 for N <= 256/512/1024
	StackCtrlShiftShift             = 2
	StackCtrlHoldoffMask     uint16 = 0xfff0 // trigger holdoff after a window, in rows x 16
	StackCtrlHoldoffShift           = 4
	StackCntRecordsMask      uint16 = 0x07ff // records accumulated so far in the current/last batch
	StackCntRecordsShift            = 0
	StackCntPhaseLastMask    uint16 = 0x3800 // phase bin of the last accepted record
	StackCntPhaseLastShift          = 11
	StackPreRowsMask         uint16 = 0x01ff // pre-trigger rows of the stack window (<= DLINE_ROWS - 64 = 448)
	StackPreRowsShift               = 0
	StackLenRowsMask         uint16 = 0x0fff // rows per stack window (<= ROWS/2/F)
	StackLenRowsShift               = 0
	StatusBIlActiveMask      uint16 = 0x0001 // interleave running (IL_EN and the matching ENC_RATE)
	StatusBIlActiveShift            = 0
	StatusBStackBusyMask     uint16 = 0x0002 // a stack batch is accumulating
	StatusBStackBusyShift           = 1
	StatusBStackDoneMask     uint16 = 0x0004 // the batch is complete (mirrored into STATUS_A.DONE)
	StatusBStackDoneShift           = 2
	StatusBFifoEmptyMask     uint16 = 0x0008 // the reader FIFO holds no word
	StatusBFifoEmptyShift           = 3
	StatusBStepBusyMask      uint16 = 0x00f0 // phase-step engine busy per counter c1..c4 (bit 4 = c1)
	StatusBStepBusyShift            = 4
	StatusBStepErrMask       uint16 = 0x0100 // a step without phasedone (sticky)
	StatusBStepErrShift             = 8
	StatusBCalSatMask        uint16 = 0x0200 // the CAL stage saturated (any core, sticky per GO)
	StatusBCalSatShift              = 9
	EyeCtrlCoreMask          uint16 = 0x000f // core to watch, 0..9 = 2*pair + ch
	EyeCtrlCoreShift                = 0
	EyeCtrlCentreMask        uint16 = 0x0ff0 // expected code
	EyeCtrlCentreShift              = 4
	EyeCtrlTolMask           uint16 = 0x7000 // glitch = |code - CENTRE| > 2^TOL
	EyeCtrlTolShift                 = 12
	EyeCtrlEnMask            uint16 = 0x8000 // eye monitor enable
	EyeCtrlEnShift                  = 15
	EyeCntCountMask          uint16 = 0xffff // glitches over the last 65536 rows (windowed like LANE_TOG, saturating)
	EyeCntCountShift                = 0
	Dbg2StepsMask            uint16 = 0x00ff // phase steps applied on the last stepped counter
	Dbg2StepsShift                  = 0
	Dbg2CselMask             uint16 = 0x0700 // which counter was stepped last
	Dbg2CselShift                   = 8
	Dbg2BusyMask             uint16 = 0x0800 // the step engine is busy
	Dbg2BusyShift                   = 11
	Dbg2ErrMask              uint16 = 0x1000 // the last step reported no phasedone
	Dbg2ErrShift                    = 12
)

// Field values: <Reg><Field><Name> (unshifted; put them with Field.Put or << Shift).
const (
	RunModeAuto              uint16 = 0 // Run.MODE: auto trigger
	RunModeNorm              uint16 = 1 // Run.MODE: normal trigger
	RunChmodeDual            uint16 = 0 // Run.CHMODE: both channels, word = {CH1, CH2}
	RunChmodeCh1             uint16 = 1 // Run.CHMODE: CH1 only, word = two consecutive CH1 samples
	RunChmodeCh2             uint16 = 2 // Run.CHMODE: CH2 only, word = two consecutive CH2 samples
	AcqCtrlEncRateR12m5      uint16 = 0 // AcqCtrl.ENC_RATE: 12.5 MHz
	AcqCtrlEncRateR50m       uint16 = 1 // AcqCtrl.ENC_RATE: 50 MHz
	AcqCtrlEncRateR100m      uint16 = 2 // AcqCtrl.ENC_RATE: 100 MHz, the IL5-100 tier
	AcqCtrlEncRateR200m      uint16 = 3 // AcqCtrl.ENC_RATE: 200 MHz, the IL5-200 over-clock tier
	IlCtrlTsrcAdc            uint16 = 0 // IlCtrl.TSRC: the converters
	IlCtrlTsrcRamp           uint16 = 1 // IlCtrl.TSRC: ramp, +1 per word
	IlCtrlTsrcColtag         uint16 = 2 // IlCtrl.TSRC: column tag {col, row[7:0]}
	IlCtrlTsrcGlitch         uint16 = 3 // IlCtrl.TSRC: 0xffff in one word of every 512, else 0
	IlCtrlReduceModeRaw      uint16 = 0 // IlCtrl.REDUCE_MODE: every sample
	IlCtrlReduceModeDecim    uint16 = 1 // IlCtrl.REDUCE_MODE: {CH1[kD], CH2[kD]}
	IlCtrlReduceModePeak     uint16 = 2 // IlCtrl.REDUCE_MODE: {min1,min2} then {max1,max2} per D
	IlCtrlReduceModeBoxcar8  uint16 = 3 // IlCtrl.REDUCE_MODE: {mean1, mean2} rounded to 8 bits per D
	IlCtrlReduceModeBoxcar16 uint16 = 4 // IlCtrl.REDUCE_MODE: {mean1 Q8.8} then {mean2 Q8.8} per D
	IlCtrlIlRateIl5100       uint16 = 0 // IlCtrl.IL_RATE: 500 MSa/s per channel
	IlCtrlIlRateIl5200       uint16 = 1 // IlCtrl.IL_RATE: 1 GSa/s per channel (over-clock)
)

// DIAG window indices (write to SelDiagIdx, then access SelDiagData).
const (
	DiagBusOeLo        uint16 = 0x00 // RW: per-ball output enable, bus balls 0..15 (J6 K5 L1 L2 L3 L4 N1 N2 P1 P2 R1 M6 N6 N3 N5 P3); effective only with DIAG_CTRL.BUS_DRV_EN
	DiagBusOeHi        uint16 = 0x01 // RW: per-ball output enable, bus balls 16..26
	DiagBusDrvLo       uint16 = 0x02 // RW: drive level, bus balls 0..15
	DiagBusDrvHi       uint16 = 0x03 // RW: drive level, bus balls 16..26
	DiagBusRdLo        uint16 = 0x04 // R: registered pad input level, bus balls 0..15
	DiagBusRdHi        uint16 = 0x05 // R: registered pad input level, bus balls 16..26
	DiagSingleCtrl     uint16 = 0x06 // RW: the five single bidirectional balls
	DiagAdcHold        uint16 = 0x07 // RW: the proven ADC recipe (owned-fpga c8ec66d) vs bus membership of L4/T2/T7
	DiagLaneIdx        uint16 = 0x08 // RW: which input LANE_TOG / LANE_LVL report
	DiagLaneTog        uint16 = 0x09 // R: toggle count of LANE_IDX over the last 65536 bus-clock cycles (saturating)
	DiagLaneLvl        uint16 = 0x0a // R: level / ever-1 / ever-0 of LANE_IDX
	DiagSnapMode       uint16 = 0x0b // RW: snapshot RAM source (v2.2, the 2048x16 snapshot; superseded by SNAP_CTRL2 in v3.0)
	DiagPairTrim       uint16 = 0x0c // RW stub: per-pair encode phase trim on counters c1..c4 (E1 = c0 is the reference); a write starts the step engine on the changed counters (STATUS_B.STEP_BUSY, DBG2); replaces PHASE_SEL; v3.0+: reads 0 in v2.2
	DiagIlDly          uint16 = 0x0d // RW stub: per-pair row-alignment delay (reset = the hop-chain latency table; at IL5-100 the LSB selects which of the two captures of a sample is taken); v3.0+: reads 0 in v2.2
	DiagSnapCtrl2      uint16 = 0x0e // RW stub: snapshot on the delay line: SNAP_POP pops ROW_COLS words per row, SNAP_REMAIN counts words; v3.0+: reads 0 in v2.2
	DiagLanemapBase    uint16 = 0x10 // R: the baked ten-core lane map (fpga/default/lanemap_seed.vh, from lanecal-2026-09-05), entry i = idx-0x10; read-only from v2.2 (a different map is a rebuild); dual mode reads CH1 from entries 0..7, CH2 from 8..15
	DiagLanemapCount          = 80
	DiagLanemapLast    uint16 = 0x5f
	DiagCalOffBase     uint16 = 0x60 // RW stub: per-core offset, core = 2*pair + ch; y = sat((x - OFF) * GAIN); v3.0+: reads 0 in v2.2
	DiagCalOffCount           = 10
	DiagCalOffLast     uint16 = 0x69
	DiagCalGainBase    uint16 = 0x6a // RW stub: per-core gain, core = 2*pair + ch; v3.0+: reads 0 in v2.2
	DiagCalGainCount          = 10
	DiagCalGainLast    uint16 = 0x73
	DiagPhaseCntBase   uint16 = 0x74 // R stub: records per phase bin in the current/last stack batch; v3.0+: reads 0 in v2.2
	DiagPhaseCntCount         = 8
	DiagPhaseCntLast   uint16 = 0x7b
	DiagCalStat        uint16 = 0x7c // R stub: CAL stage saturation; v3.0+: reads 0 in v2.2
	DiagCapSelBase     uint16 = 0x7d // R stub: the static capture choice per pair k = idx-0x7d (build constant, for the calibration record and the app's sanity check); v3.0+: reads 0 in v2.2
	DiagCapSelCount           = 5
	DiagCapSelLast     uint16 = 0x81
	DiagBusgenCtl      uint16 = 0x82 // RW: 27-ball bus generator: control
	DiagBusgenPatBase  uint16 = 0x83 // RW: 27-ball bus generator: the word driven in each phase, two entries per phase, ball order J6 K5 L1 L2 L3 L4 N1 N2 P1 P2 R1 M6 N6 N3 N5 P3 R3 R4 R5 R6 R7 T2 T3 T4 T5 T6 T7
	DiagBusgenPatCount        = 10
	DiagBusgenPatLast  uint16 = 0x8c
	DiagBusgenAux      uint16 = 0x8d // RW: 27-ball bus generator: what the four clock-shaped balls carry while EN
	DiagBuscapCtl      uint16 = 0x8e // RW: 27-ball bus capture: control and status
	DiagBusgenOeLo     uint16 = 0x8f // RW: 27-ball bus generator: per-ball drive mask, low half — ANDed with BUSGEN_CTL.OE_PH so a subset of the group can be driven while the rest is listened to (BUSCAP's departure trigger only watches the balls this mask leaves alone)
	DiagBusgenOeHi     uint16 = 0x90 // RW: 27-ball bus generator: per-ball drive mask, high half
	DiagSrclkCtrl      uint16 = 0x91 // RW: counted-edge crank: sources, control ball, snapshot coupling and the hardware abort
	DiagSrclkN         uint16 = 0x92 // RW: counted-edge crank: how many edges, and how fast
	DiagSrclkDly       uint16 = 0x93 // RW: counted-edge crank: arm-to-first-edge delay, so one snapshot holds PRE and POST
	DiagSrclkArm       uint16 = 0x94 // RW: counted-edge crank: keyed arm / stop / clear strobe (no stored state)
	DiagSrclkStat      uint16 = 0x95 // R: counted-edge crank: status (read while BUSY = 0; the crossing is per-bit)
	DiagSrclkCntF2     uint16 = 0x96 // R: counted-edge crank: edges emitted on F2 since arm
	DiagSrclkCntJ2     uint16 = 0x97 // R: counted-edge crank: edges emitted on J2 since arm
	DiagSrclkLife      uint16 = 0x98 // R: counted-edge crank: the whole-configuration edge ceiling
	DiagSrclkDep       uint16 = 0x99 // R: counted-edge crank: the departure report, latched by the hardware abort
	DiagSrclkCntD1     uint16 = 0x9a // R: counted-edge crank: edges emitted on D1 since arm
	DiagSrclkArrD1     uint16 = 0x9b // R: counted-edge crank: edges present on the D1 pad since arm
	DiagSrclkArrP6     uint16 = 0x9c // R: counted-edge crank: MAX V responses to D1 seen at P6 since arm
	DiagSrclkW         uint16 = 0x9d // RW: counted-edge crank: pulse width, held independent of the period
	DiagBusgenPre      uint16 = 0x9e // RW: 27-ball bus generator: phase-advance prescaler, so the group can be driven slowly
	DiagReservedBase   uint16 = 0x9f
)

// DIAG window fields: Diag<Entry><Field>Mask / Shift.
const (
	DiagBusOeHiOeMask           uint16 = 0x07ff // bus balls 16..26 (R3 R4 R5 R6 R7 T2 T3 T4 T5 T6 T7)
	DiagBusOeHiOeShift                 = 0
	DiagBusDrvHiDrvMask         uint16 = 0x07ff // bus balls 16..26
	DiagBusDrvHiDrvShift               = 0
	DiagBusRdHiRdMask           uint16 = 0x07ff // bus balls 16..26
	DiagBusRdHiRdShift                 = 0
	DiagSingleCtrlOeMask        uint16 = 0x001f // output enable for the five single bidirectionals F3 F5 G5 D3 F7 (bit 0 = F3)
	DiagSingleCtrlOeShift              = 0
	DiagSingleCtrlDrvMask       uint16 = 0x1f00 // drive level for F3 F5 G5 D3 F7 (bit 8 = F3)
	DiagSingleCtrlDrvShift             = 8
	DiagAdcHoldL4Mask           uint16 = 0x0001 // hold L4 static 1 (reset 1); 0 = L4 is a bus member
	DiagAdcHoldL4Shift                 = 0
	DiagAdcHoldT2Mask           uint16 = 0x0002 // hold T2 static 1 (reset 1); 0 = T2 is a bus member
	DiagAdcHoldT2Shift                 = 1
	DiagAdcHoldT7Mask           uint16 = 0x0004 // hold T7 static 1 (reset 1); 0 = T7 is a bus member
	DiagAdcHoldT7Shift                 = 2
	DiagLaneIdxIdxMask          uint16 = 0x007f // 0x00..0x4f lanes 0..79, 0x50..0x6a bus balls 0..26, 0x70..0x74 singles F3 F5 G5 D3 F7, 0x78 P6, 0x79 A2, 0x7a B1, 0x7b K2, 0x7c B11, 0x7d J1 (listen-only input balls the factory reads; B11 is MAXV-INTERFACE.md s4's only far-end-facing input in the burst-terminator loop)
	DiagLaneIdxIdxShift                = 0
	DiagLaneLvlLevelMask        uint16 = 0x0001 // current registered level
	DiagLaneLvlLevelShift              = 0
	DiagLaneLvlEver1Mask        uint16 = 0x0002 // seen 1 since LANE_GATE reset
	DiagLaneLvlEver1Shift              = 1
	DiagLaneLvlEver0Mask        uint16 = 0x0004 // seen 0 since LANE_GATE reset
	DiagLaneLvlEver0Shift              = 2
	DiagSnapModeSliceMask       uint16 = 0x0007 // slice recorded per clock: 0..4 = lanes 0-15..64-79, 5 = bus 0..15, 6 = {bus 16..26, P6, singles}, 7 = 5-word all-lane
	DiagSnapModeSliceShift             = 0
	DiagPairTrimE2Mask          uint16 = 0x000f // pair E2 trim, signed 4-bit, 125 ps steps, saturating at +-7
	DiagPairTrimE2Shift                = 0
	DiagPairTrimE3Mask          uint16 = 0x00f0 // pair E3 trim
	DiagPairTrimE3Shift                = 4
	DiagPairTrimE4Mask          uint16 = 0x0f00 // pair E4 trim
	DiagPairTrimE4Shift                = 8
	DiagPairTrimE5Mask          uint16 = 0xf000 // pair E5 trim
	DiagPairTrimE5Shift                = 12
	DiagIlDlyE1Mask             uint16 = 0x0003 // pair E1 row-alignment delay in c0 cycles
	DiagIlDlyE1Shift                   = 0
	DiagIlDlyE2Mask             uint16 = 0x000c // pair E2
	DiagIlDlyE2Shift                   = 2
	DiagIlDlyE3Mask             uint16 = 0x0030 // pair E3
	DiagIlDlyE3Shift                   = 4
	DiagIlDlyE4Mask             uint16 = 0x00c0 // pair E4
	DiagIlDlyE4Shift                   = 6
	DiagIlDlyE5Mask             uint16 = 0x0300 // pair E5
	DiagIlDlyE5Shift                   = 8
	DiagSnapCtrl2RowsMask       uint16 = 0x01ff // rows to capture (<= DLINE_ROWS)
	DiagSnapCtrl2RowsShift             = 0
	DiagSnapCtrl2SrcMask        uint16 = 0x0600 // 0 = raw 80 lanes (post-hop, coherent), 1 = assembled core row (10 x 8), 2 = post-CAL row, 3 = {bus 26..0, singles, P6, K2 level, ...} (the E3 bus view)
	DiagSnapCtrl2SrcShift              = 9
	DiagSnapCtrl2DecimMask      uint16 = 0x7800 // one row per 2^DECIM c0 cycles
	DiagSnapCtrl2DecimShift            = 11
	DiagLanemapLaneMask         uint16 = 0x007f // source lane (0..79) feeding core (i>>4), bit (i&15) of entry i; core k = pair E(k+1), bits 7..0 CH1, 15..8 CH2
	DiagLanemapLaneShift               = 0
	DiagCalOffOffMask           uint16 = 0x00ff // signed offset in codes, subtracted before the gain
	DiagCalOffOffShift                 = 0
	DiagCalGainGainMask         uint16 = 0x01ff // Q1.8 gain 0.75..1.996, reset 0x100
	DiagCalGainGainShift               = 0
	DiagPhaseCntCountMask       uint16 = 0xffff // records accumulated into phase bin i = idx-0x74
	DiagPhaseCntCountShift             = 0
	DiagCalStatSatMask          uint16 = 0x03ff // saturation seen per core since GO (bit = core, sticky)
	DiagCalStatSatShift                = 0
	DiagCapSelJMask             uint16 = 0x0007 // capture clock of pair k = c((k+J) mod 5)
	DiagCapSelJShift                   = 0
	DiagCapSelNegMask           uint16 = 0x0008 // negative-edge capture
	DiagCapSelNegShift                 = 3
	DiagCapSelHopsMask          uint16 = 0x0030 // hop stages into c0
	DiagCapSelHopsShift                = 4
	DiagBusgenCtlEnMask         uint16 = 0x0001 // the generator owns the 27 balls (overrides the DIAG bus drive)
	DiagBusgenCtlEnShift               = 0
	DiagBusgenCtlRateMask       uint16 = 0x0006 // phase clock: 0 = clk50, 1 = clk100, 2 = cap_clk (200 MHz), 3 = clk (C2)
	DiagBusgenCtlRateShift             = 1
	DiagBusgenCtlNphaseMask     uint16 = 0x0038 // phases per rotation minus 1 (0 = 1 phase .. 4 = the factory's 5)
	DiagBusgenCtlNphaseShift           = 3
	DiagBusgenCtlOneshotMask    uint16 = 0x0040 // stop after one rotation instead of running free
	DiagBusgenCtlOneshotShift          = 6
	DiagBusgenCtlRunMask        uint16 = 0x0080 // start (write 1; reads back the generator's running state)
	DiagBusgenCtlRunShift              = 7
	DiagBusgenCtlOePhMask       uint16 = 0x1f00 // output enable per phase, bit k = phase k (0 = release the group)
	DiagBusgenCtlOePhShift             = 8
	DiagBusgenCtlOeInvMask      uint16 = 0x2000 // invert every OE_PH bit
	DiagBusgenCtlOeInvShift            = 13
	DiagBusgenPatBitsMask       uint16 = 0xffff // phase (idx-0x83)>>1: low word = balls 0..15, high word = balls 16..26
	DiagBusgenPatBitsShift             = 0
	DiagBusgenAuxK2Mask         uint16 = 0x0007 // K2 source: 0 = the DIAG_CTRL 50 MHz forward, 1 = 0, 2 = 1, 3 = the phase clock, 4 = phase clock / 2, 5 = one tick per rotation, 6 = the inverse of the generator drive enable (the factory's K1 shape: low while the group is driven), 7 = the drive enable itself
	DiagBusgenAuxK2Shift               = 0
	DiagBusgenAuxD1Mask         uint16 = 0x0038 // D1 source, same encoding (D1 is an output in the factory image; DIAG drives it constant otherwise)
	DiagBusgenAuxD1Shift               = 3
	DiagBusgenAuxD2Mask         uint16 = 0x01c0 // D2 source, same encoding (0 = the DIAG_CTRL level)
	DiagBusgenAuxD2Shift               = 6
	DiagBusgenAuxG2Mask         uint16 = 0x0e00 // G2 source, same encoding (0 = the DIAG_CTRL level)
	DiagBusgenAuxG2Shift               = 9
	DiagBusgenAuxK1Mask         uint16 = 0x7000 // K1 source, same encoding (0 = the DIAG_CTRL level). The factory drives K1 from REG:X6Y4M2, whose inverse is the output enable of 24 of the 27 bus balls (the acq2 analysis branch), so code 6 is the posture to reproduce
	DiagBusgenAuxK1Shift               = 12
	DiagBuscapCtlEnMask         uint16 = 0x0001 // the snapshot RAM records the whole 32-bit bus view (two words per sample: balls 0..15, then {singles 3..0, P6, balls 26..16}, both halves from the same bus tick), 1024 samples one every other tick
	DiagBuscapCtlEnShift               = 0
	DiagBuscapCtlTrigMask       uint16 = 0x0002 // arm on a departure instead of immediately: the posture is latched at arm and recording starts on the first sample where a ball the generator is not driving differs from it
	DiagBuscapCtlTrigShift             = 1
	DiagBuscapCtlTriggeredMask  uint16 = 0x0004 // read-only: the trigger fired in this run
	DiagBuscapCtlTriggeredShift        = 2
	DiagBuscapCtlWaitingMask    uint16 = 0x0008 // read-only: armed and waiting for the departure
	DiagBuscapCtlWaitingShift          = 3
	DiagBuscapCtlConfirmMask    uint16 = 0x0030 // how many consecutive samples a departure must hold before it counts: 0 = 1 (any single sample), 1 = 2, 2 = 4, 3 = 8. A lone sample is not evidence: with the group switching hard, a floating ball reads low for one sample often enough to fire a 1-sample trigger in 6 runs of 10, and the record then shows it already back at its idle level (the acq2 analysis branch)
	DiagBuscapCtlConfirmShift          = 4
	DiagBusgenOeLoMaskMask      uint16 = 0xffff // bit i enables the generator's drive on bus ball i, balls 0..15 (J6 K5 L1 L2 L3 L4 N1 N2 P1 P2 R1 M6 N6 N3 N5 P3); reset 0xffff
	DiagBusgenOeLoMaskShift            = 0
	DiagBusgenOeHiMaskMask      uint16 = 0x07ff // bit i enables the generator's drive on bus ball 16+i (R3 R4 R5 R6 R7 T2 T3 T4 T5 T6 T7); reset 0x7ff
	DiagBusgenOeHiMaskShift            = 0
	DiagSrclkCtrlF2SrcMask      uint16 = 0x0003 // what drives ball F2; code 3 decodes as ZERO
	DiagSrclkCtrlF2SrcShift            = 0
	DiagSrclkCtrlJ2SrcMask      uint16 = 0x000c // what drives ball J2, same encoding
	DiagSrclkCtrlJ2SrcShift            = 2
	DiagSrclkCtrlCtrlG2Mask     uint16 = 0x0010 // RESERVED AND REFUSED in this build: an arm with this bit set is rejected with REFUSE = 7. G2's DDIO runs on busclk, which can be cap_clk, so routing the clk100 emitter to it creates a 100 -> 200 MHz transfer into the cell's own input flop, measured at -0.735 ns combinational and -1.716 ns registered against a domain with 0.2 ns to spare (the SDC false-paths G2's pad, not that flop). The crosstalk control is J2 instead: a DDIO on clk100, the emitter's own domain, costing no crossing, and being the other SRAM-clock candidate it is the more useful comparison
	DiagSrclkCtrlCtrlG2Shift           = 4
	DiagSrclkCtrlSnapOnArmMask  uint16 = 0x0020 // RESERVED AND NOT WIRED in this build: setting it does nothing. Coupling the crank into the snapshot arm is the one new path into an existing, timing-critical block, and it put the snapshot arm downstream of an interlock that reads floating inputs — an unknown on the released bus then blocks the arm entirely. The app arms the snapshot itself immediately before arming the crank, and the edge-lock proof is the delay-shift rung, not the pre/post split
	DiagSrclkCtrlSnapOnArmShift        = 5
	DiagSrclkCtrlD1SrcMask      uint16 = 0x0300 // what drives ball D1; code 3 decodes as LEGACY
	DiagSrclkCtrlD1SrcShift            = 8
	DiagSrclkCtrlGuardMask      uint16 = 0x00c0 // the hardware abort watchdog: which monitored signals abort the burst the moment one moves
	DiagSrclkCtrlGuardShift            = 6
	DiagSrclkNNedgeMask         uint16 = 0x03ff // pad rising edges this arm will emit, 0..1023. 0 emits nothing. There is no free-run encoding and no wider field: 1023 is the per-arm ceiling because the register has no more bits
	DiagSrclkNNedgeShift               = 0
	DiagSrclkNDivMask           uint16 = 0x7c00 // burst shape: f_pad = 100 MHz / 2^DIV (0 = a 5 ns DDIO pulse per clk100 cycle, 1 = 50 MHz, 4 = 6.25 MHz, 7 = 781 kHz). High time is half the period, so DIV varies rate and pulse width together. Latched at arm; it never free-runs
	DiagSrclkNDivShift                 = 10
	DiagSrclkDlyDlyMask         uint16 = 0x03ff // clk100 ticks from the accepted arm (after the guard baseline completes) to the first edge, 0..1023 = 0..10.23 us. With SNAP_ON_ARM the record carries its own baseline. Latched at arm
	DiagSrclkDlyDlyShift               = 0
	DiagSrclkArmKeyMask         uint16 = 0x00ff // must be 0xA5 in the SAME write, or the whole word is ignored (reads back 0x00a5)
	DiagSrclkArmKeyShift               = 0
	DiagSrclkArmArmMask         uint16 = 0x0100 // write-1 strobe, self-clearing, edge-triggered: load the budget and start. Ignored unless every interlock in SRCLK_STAT.REFUSE holds; a re-arm during a burst is ignored and CANNOT extend a budget
	DiagSrclkArmArmShift               = 8
	DiagSrclkArmStopMask        uint16 = 0x0200 // write-1 strobe: end the burst now, park both balls at 0, set ABORTED
	DiagSrclkArmStopShift              = 9
	DiagSrclkArmClrMask         uint16 = 0x0400 // write-1 strobe: clear ABORTED / REFUSED / the departure report. Does NOT clear SRCLK_LIFE — nothing does
	DiagSrclkArmClrShift               = 10
	DiagSrclkStatRemainMask     uint16 = 0x03ff // edges still owed on this arm
	DiagSrclkStatRemainShift           = 0
	DiagSrclkStatBusyMask       uint16 = 0x0400 // a burst is in flight (guard baseline, delay, or emitting)
	DiagSrclkStatBusyShift             = 10
	DiagSrclkStatAbortedMask    uint16 = 0x0800 // sticky: the guard fired or STOP was written; ARM is refused until CLR
	DiagSrclkStatAbortedShift          = 11
	DiagSrclkStatRefusedMask    uint16 = 0x1000 // sticky: the last keyed ARM was rejected by an interlock
	DiagSrclkStatRefusedShift          = 12
	DiagSrclkStatRefuseMask     uint16 = 0xe000 // why: 0 = accepted; 1 = no CRANK source, or DIAG_CTRL.F2_SEL/J2_SEL not both 0; 2 = the 27-ball group is not in its released-high rest posture; 3 = NEDGE = 0; 4 = busy, or the guard baseline is not ready; 5 = ABORTED is set; 6 = would exceed the lifetime ceiling; 7 = GUARD off with NEDGE > 1, or CTRL_G2 without BUSGEN_CTL.RATE = 1
	DiagSrclkStatRefuseShift           = 13
	DiagSrclkCntF2EmittedMask   uint16 = 0xffff // rising transitions of the data presented to F2's DDIO cell since the last accepted arm, counted in clk100 — the cell's own domain — from the FINAL per-ball mux output. This witnesses EMISSION, not arrival: a DDIO output port may not feed core logic on Cyclone IV, so no register in this image can report a pad level on F2/J2. Saturating
	DiagSrclkCntF2EmittedShift         = 0
	DiagSrclkCntJ2EmittedMask   uint16 = 0xffff // as SRCLK_CNT_F2, for J2
	DiagSrclkCntJ2EmittedShift         = 0
	DiagSrclkLifeEdgesMask      uint16 = 0xffff // emitter edges since this fabric was configured, saturating at the build ceiling 4096. An arm is refused unless EDGES + NEDGE <= 4096, so the ceiling is exact. There is no clear path in the fabric: only a reload resets it, which is reboot-recoverable (CRAM only, no flash)
	DiagSrclkLifeEdgesShift            = 0
	DiagSrclkDepGrpMask         uint16 = 0x003f // which group moved since the arm: bits 0..4 = lanes 0-15, 16-31, 32-47, 48-63, 64-79; bit 5 = the 27 bus balls / 5 singles / P6. The per-signal truth is already in LANE_IDX + LANE_LVL.EVER0/EVER1 over the same gate window, so this is a 6-bit summary
	DiagSrclkDepGrpShift               = 0
	DiagSrclkDepAbortEdgeMask   uint16 = 0xffc0 // the edge index in flight when the guard fired (0 = none)
	DiagSrclkDepAbortEdgeShift         = 6
	DiagSrclkCntD1EmittedMask   uint16 = 0xffff // rising transitions of the data presented to D1's IOE output register since the last accepted arm, counted in clk100. EMISSION, exactly as SRCLK_CNT_F2. Saturating
	DiagSrclkCntD1EmittedShift         = 0
	DiagSrclkArrD1ArrivedMask   uint16 = 0xffff // rising transitions of D1's IOE INPUT register — the PAD NODE of the ball we are driving, sampled in clk100 while we drive it. ARRIVAL AT OUR OWN BALL: a count equal to NEDGE proves the output driver switched and the pad crossed both 3.3-V LVTTL thresholds. It does NOT prove the edge reached anything beyond the ball. Excluded from mon, moved, dep_grp and GUARD by construction. Valid for DIV >= 2 only. Saturating
	DiagSrclkArrD1ArrivedShift         = 0
	DiagSrclkArrP6ArrivedMask   uint16 = 0xffff // rising transitions of P6, two-flop synchronised into clk100, since the last accepted arm. ARRIVAL AT THE FAR DIE: nothing inside the Cyclone drives P6. [BENCH] P6 = (NOT D1) OR D2, 9/9, so with D1_SRC = CRANK and DIAG_CTRL.D2 = 0 this predicts ARRIVED == NEDGE exactly. With D2 = 1, P6 is constant and this predicts 0 — the negative control on the witness itself. P6 is masked out of moved/dep_grp/GUARD whenever D1_SRC = CRANK, because a D1 crank moves it by construction and would otherwise abort every burst at edge 1 and report a phantom departure. Its per-signal truth stays readable at LANE_IDX 0x78. Saturating
	DiagSrclkArrP6ArrivedShift         = 0
	DiagSrclkWHighMask          uint16 = 0x03ff // pulse HIGH time in clk100 ticks (10 ns each), 1..1023, INDEPENDENT of the period. 0 selects the legacy shape where high time is half the period and DIV varies rate and width together. This exists because every corner measured so far is confounded: the D1 -> far end -> P6 loop returns every edge below 48.8 kHz and none above 97.7 kHz, and DIV moved the pulse width and the repetition rate at the same time, so 'the node needs N us to charge after D1 releases it' and 'the far end needs a minimum width to see the pulse' predict the identical table. Holding the period and sweeping HIGH separates them. Refused unless HIGH < the period, and DIV is capped at 23 in width mode so the period counter cannot overflow. Latched at arm
	DiagSrclkWHighShift                = 0
	DiagBusgenPrePreMask        uint16 = 0xffff // phase-advance prescaler: the generator advances one phase every PRE+1 bus-clock ticks, so a phase lasts (PRE+1) x 20 ns at RATE 0. 0 is the original behaviour, one phase per tick. This exists because EVERY experiment ever run on the 27-ball group has been fast: the generator's slowest phase was one bus-clock tick, about 20 ns, and its slowest pulse about 100 ns at five phases. The D1 loop then measured the only observable far-end path and found it passes a pulse only if it is wider than about 9.4 us (the acq2 analysis branch). If the bus group's far end filters anything like that, no stimulus this project has ever applied to those balls — 107 departure-armed conditions, the leave-one-out sweeps, roughly 4,300 static postures — was wide enough to be seen. At RATE 0 a prescale of 511 gives a 10.24 us phase, just past that threshold, and 65535 gives 1.31 ms
	DiagBusgenPrePreShift              = 0
)

// DIAG window field values: Diag<Entry><Field><Name>.
const (
	DiagSnapCtrl2SrcLanes    uint16 = 0 // DiagSnapCtrl2.SRC: raw 80 lanes
	DiagSnapCtrl2SrcCores    uint16 = 1 // DiagSnapCtrl2.SRC: assembled core row
	DiagSnapCtrl2SrcCal      uint16 = 2 // DiagSnapCtrl2.SRC: post-CAL row
	DiagSnapCtrl2SrcBus      uint16 = 3 // DiagSnapCtrl2.SRC: bus view
	DiagSrclkCtrlF2SrcLegacy uint16 = 0 // DiagSrclkCtrl.F2_SRC: the DIAG_CTRL.F2_SEL level (reset; bit-for-bit the pre-crank image)
	DiagSrclkCtrlF2SrcZero   uint16 = 1 // DiagSrclkCtrl.F2_SRC: static 0 regardless of DIAG_CTRL
	DiagSrclkCtrlF2SrcCrank  uint16 = 2 // DiagSrclkCtrl.F2_SRC: the counted-edge emitter; parked static 0 between bursts
	DiagSrclkCtrlJ2SrcLegacy uint16 = 0 // DiagSrclkCtrl.J2_SRC: the DIAG_CTRL.J2_SEL level (reset)
	DiagSrclkCtrlJ2SrcZero   uint16 = 1 // DiagSrclkCtrl.J2_SRC: static 0
	DiagSrclkCtrlJ2SrcCrank  uint16 = 2 // DiagSrclkCtrl.J2_SRC: the counted-edge emitter
	DiagSrclkCtrlD1SrcLegacy uint16 = 0 // DiagSrclkCtrl.D1_SRC: the BUSGEN_AUX.D1 level (reset; D1 undriven, its acquisition rest posture)
	DiagSrclkCtrlD1SrcZero   uint16 = 1 // DiagSrclkCtrl.D1_SRC: static 0 regardless of BUSGEN_AUX
	DiagSrclkCtrlD1SrcCrank  uint16 = 2 // DiagSrclkCtrl.D1_SRC: the counted-edge emitter, SDR on clk100. D1 is already bidir with a fabric OE, so this costs no pad direction change and no DDIO cell — and it is the only ball on this device with BOTH a pad readback (SRCLK_ARR_D1) and a far-end witness (SRCLK_ARR_P6, since [BENCH] P6 = (NOT D1) OR D2). Refused unless DIV >= 2, which keeps the SDR shape bit-identical to the DDIO one and the narrowest phase 2 samples wide
	DiagSrclkCtrlGuardOff    uint16 = 0 // DiagSrclkCtrl.GUARD: no hardware abort; only permitted with NEDGE = 1
	DiagSrclkCtrlGuardLanes  uint16 = 1 // DiagSrclkCtrl.GUARD: the 80 ADC lanes (reset)
	DiagSrclkCtrlGuardAll    uint16 = 2 // DiagSrclkCtrl.GUARD: the 80 lanes plus the 27 bus balls, 5 singles and P6
)

// Access is the read/write capability of a register.
type Access uint8

// The access a register grants: read, write or both.
const (
	AccR  Access = 1
	AccW  Access = 2
	AccRW Access = 3
)

// CanWrite is whether the register accepts writes.
// TRLC-LINKS: REQ-BRD-011
func (a Access) CanWrite() bool { return a&AccW != 0 }

// EnumValue is a named value of a field.
type EnumValue struct {
	Name  string
	Value uint16
	Desc  string
}

// Field is a named bit range of a 16-bit word.
type Field struct {
	Name  string
	Mask  uint16
	Shift uint8
	Enum  []EnumValue // named values, if any (unshifted)
	Desc  string
}

// Register describes one selector of the map.
type Register struct {
	Name       string
	Sel        uint16
	Since      uint16 // schema version that introduced it
	Access     Access
	Pop        bool // pop-on-read port: every read advances the source
	Strobe     bool // write strobe: the written word is decoded, nothing is stored
	Const      bool // read value is the fixed ConstValue
	ConstValue uint16
	AliasOf    string // read alias of another register (shares its pop)
	Stub       bool   // not implemented by this fabric increment: reads 0, writes ignored
	Fields     []Field
	Desc       string
}

// DiagEntry describes one index (or Count consecutive indices) of the DIAG window.
type DiagEntry struct {
	Name   string
	Idx    uint16
	Count  int
	Access Access
	Stub   bool // not implemented by this fabric increment: reads 0, writes ignored
	Fields []Field
	Desc   string
}

// Opcode is one accepted payload of the opcode strobe register.
type Opcode struct {
	Name  string
	Value uint16
	Desc  string
}

// MaskSel reduces a selector to the bits the fabric decodes.
// TRLC-LINKS: REQ-BRD-011
func MaskSel(sel uint16) uint16 { return sel & SelMask }

// Registers returns the register table in declaration order (a fresh copy).
// TRLC-LINKS: REQ-BRD-011
func Registers() []Register { return append([]Register(nil), registers...) }

// BySel returns the register decoded at sel (after MaskSel).
// TRLC-LINKS: REQ-BRD-011
func BySel(sel uint16) (Register, bool) {
	sel = MaskSel(sel)
	for i := range registers { // by index: a Register is copied only when found
		if registers[i].Sel == sel {
			return registers[i], true
		}
	}
	return Register{}, false
}

// Undecoded returns the selectors the contract keeps undecoded (read 0, writes
// ignored; the vendor arm/halt words), a fresh copy.
// TRLC-LINKS: REQ-BRD-011
func Undecoded() []uint16 { return append([]uint16(nil), undecoded...) }

// CheckIdentity compares the four identity words read from a fabric against this
// interface and returns a descriptive error on the first mismatch (fabric-ID,
// then version magic, then build-ID). A nil error means the fabric is the one
// this package was generated for.
// TRLC-LINKS: REQ-BRD-011
func CheckIdentity(buildLo, buildHi, version, fabric uint16) error {
	if fabric != FabricID {
		return fmt.Errorf("iface: FABRIC_ID 0x%04x, want 0x%04x (not the sds1000cml-default image)", fabric, FabricID)
	}
	if version != VersionMagic {
		return fmt.Errorf("iface: VERSION 0x%04x, want 0x%04x", version, VersionMagic)
	}
	if got := uint32(buildHi)<<16 | uint32(buildLo); got != BuildID {
		return fmt.Errorf("iface: build-ID 0x%08x, want 0x%08x (mispaired fabric/app build)", got, BuildID)
	}
	return nil
}

var registers = []Register{
	{Name: "BURST_ALIAS", Sel: SelBurstAlias, Since: 2, Access: AccR, Pop: true, Strobe: false, Const: false, ConstValue: 0x0000, AliasOf: "BURST", Stub: false, Fields: nil, Desc: "same as BURST (DMA/prefetch-engine friendly: the CS1 base address)"},
	{Name: "CLK_STAT", Sel: SelClkStat, Since: 2, Access: AccR, Pop: false, Strobe: false, Const: false, ConstValue: 0x0000, AliasOf: "", Stub: false, Fields: []Field{{Name: "PLLA_LOCK", Mask: 0x0001, Shift: 0, Desc: "PLL A (M2 -> the 200 MHz encode/capture phases) locked"}, {Name: "PLLB_LOCK", Mask: 0x0002, Shift: 1, Desc: "PLL B (bus clock) locked"}, {Name: "RATIO", Mask: 0xfff0, Shift: 4, Desc: "M2-vs-C2 ratio: M2 edges per 4096 C2 cycles, /16, saturating"}}, Desc: "clock status"},
	{Name: "DIAG_IDX", Sel: SelDiagIdx, Since: 2, Access: AccRW, Pop: false, Strobe: false, Const: false, ConstValue: 0x0000, AliasOf: "", Stub: false, Fields: []Field{{Name: "IDX", Mask: 0x00ff, Shift: 0, Desc: "window index (see the DIAG window table)"}}, Desc: "index into the diagnostic window (DIAG_DATA)"},
	{Name: "DIAG_DATA", Sel: SelDiagData, Since: 2, Access: AccRW, Pop: false, Strobe: false, Const: false, ConstValue: 0x0000, AliasOf: "", Stub: false, Fields: nil, Desc: "the 16-bit diagnostic window selected by DIAG_IDX (layout per index in the DIAG window table)"},
	{Name: "BUILDID_LO", Sel: SelBuildidLo, Since: 2, Access: AccR, Pop: false, Strobe: false, Const: false, ConstValue: 0x0000, AliasOf: "", Stub: false, Fields: nil, Desc: "schema build-ID low word (the app checks it against iface.BuildID)"},
	{Name: "BUILDID_HI", Sel: SelBuildidHi, Since: 2, Access: AccR, Pop: false, Strobe: false, Const: false, ConstValue: 0x0000, AliasOf: "", Stub: false, Fields: nil, Desc: "schema build-ID high word"},
	{Name: "VERSION", Sel: SelVersion, Since: 2, Access: AccR, Pop: false, Strobe: false, Const: true, ConstValue: 0x00a3, AliasOf: "", Stub: false, Fields: nil, Desc: "fabric self-check magic 0x00A3 (schema version 3)"},
	{Name: "FABRIC_ID", Sel: SelFabricID, Since: 2, Access: AccR, Pop: false, Strobe: false, Const: true, ConstValue: 0xa2f1, AliasOf: "", Stub: false, Fields: nil, Desc: "0xA2F1 = the default image"},
	{Name: "OPCODE", Sel: SelOpcode, Since: 2, Access: AccW, Pop: false, Strobe: true, Const: false, ConstValue: 0x0000, AliasOf: "", Stub: false, Fields: nil, Desc: "capture opcode strobe: RESET / GO (arm or re-arm, only while RUN) / HALT / REWIND / STACK_CLEAR; any other value is ignored"},
	{Name: "RUN", Sel: SelRun, Since: 2, Access: AccRW, Pop: false, Strobe: false, Const: false, ConstValue: 0x0000, AliasOf: "", Stub: false, Fields: []Field{{Name: "MODE", Mask: 0x0003, Shift: 0, Desc: "0=auto 1=norm", Enum: []EnumValue{{"AUTO", 0, "auto trigger"}, {"NORM", 1, "normal trigger"}}}, {Name: "RUN", Mask: 0x0004, Shift: 2, Desc: "1=running (GO is accepted only while set)"}, {Name: "STREAM", Mask: 0x0008, Shift: 3, Desc: "1=gapless ring: the record never finalizes, the drain chases the write pointer"}, {Name: "CHMODE", Mask: 0x0030, Shift: 4, Desc: "0=dual 20480x2, 1=CH1 only 40960, 2=CH2 only 40960", Enum: []EnumValue{{"DUAL", 0, "both channels, word = {CH1, CH2}"}, {"CH1", 1, "CH1 only, word = two consecutive CH1 samples"}, {"CH2", 2, "CH2 only, word = two consecutive CH2 samples"}}}, {Name: "STACK", Mask: 0x0040, Shift: 6, Desc: "stack (accumulate) enable: one batch of STACK_N records per GO, readout through BURST (06-TIERS §1.4); v3.0+ (stack, v3.1): reads 0 in v2.2"}, {Name: "REDUCE", Mask: 0x0080, Shift: 7, Desc: "reduce unit on (IL_CTRL.REDUCE_MODE; mode 0 with REDUCE=1 is RAW) (06-TIERS §1.5); v3.0+ (reduce, v3.2): reads 0 in v2.2"}}, Desc: "run / mode control"},
	{Name: "DECIM_LO", Sel: SelDecimLo, Since: 2, Access: AccRW, Pop: false, Strobe: false, Const: false, ConstValue: 0x0000, AliasOf: "", Stub: false, Fields: nil, Desc: "decimation factor D, low word (cap_tick once per D samples; the reduce unit's block length)"},
	{Name: "DECIM_HI", Sel: SelDecimHi, Since: 2, Access: AccRW, Pop: false, Strobe: false, Const: false, ConstValue: 0x0000, AliasOf: "", Stub: false, Fields: nil, Desc: "decimation factor, high word"},
	{Name: "PRETRIG_LO", Sel: SelPretrigLo, Since: 2, Access: AccRW, Pop: false, Strobe: false, Const: false, ConstValue: 0x0000, AliasOf: "", Stub: false, Fields: nil, Desc: "pre-trigger samples (words), low word (<= PRETRIG_MAX; IL5 modes use multiples of ROW_COLS)"},
	{Name: "PRETRIG_HI", Sel: SelPretrigHi, Since: 2, Access: AccRW, Pop: false, Strobe: false, Const: false, ConstValue: 0x0000, AliasOf: "", Stub: false, Fields: nil, Desc: "pre-trigger samples, high word"},
	{Name: "POSTTRIG_LO", Sel: SelPosttrigLo, Since: 2, Access: AccRW, Pop: false, Strobe: false, Const: false, ConstValue: 0x0000, AliasOf: "", Stub: false, Fields: nil, Desc: "post-trigger samples (words), low word"},
	{Name: "POSTTRIG_HI", Sel: SelPosttrigHi, Since: 2, Access: AccRW, Pop: false, Strobe: false, Const: false, ConstValue: 0x0000, AliasOf: "", Stub: false, Fields: nil, Desc: "post-trigger samples, high word"},
	{Name: "BURST", Sel: SelBurst, Since: 2, Access: AccR, Pop: true, Strobe: false, Const: false, ConstValue: 0x0000, AliasOf: "", Stub: false, Fields: []Field{{Name: "CH1", Mask: 0xff00, Shift: 8, Desc: "CH1 sample (dual mode) or the first of two consecutive samples (single-channel mode); stack readout: (sum >> STACK_CTRL.SHIFT)[15:8]"}, {Name: "CH2", Mask: 0x00ff, Shift: 0, Desc: "CH2 sample (dual mode) or the second consecutive sample (single-channel mode); stack readout: (sum >> STACK_CTRL.SHIFT)[7:0]"}}, Desc: "pop-on-read record word w = ROW_COLS*row + col of the drain window (row-major, column-minor, time order in every mode); a pop on an empty source returns the last word and counts POP_MON.UNDERRUN"},
	{Name: "BURST_REMAIN", Sel: SelBurstRemain, Since: 2, Access: AccR, Pop: false, Strobe: false, Const: false, ConstValue: 0x0000, AliasOf: "", Stub: false, Fields: []Field{{Name: "READY", Mask: 0x8000, Shift: 15, Desc: "1=a record (or a stack batch) is available for drain"}, {Name: "REMAIN", Mask: 0x7fff, Shift: 0, Desc: "words remaining to pop through BURST within the drain window (stream: words available)"}}, Desc: "drain flow control"},
	{Name: "STATUS_A", Sel: SelStatusA, Since: 2, Access: AccR, Pop: false, Strobe: false, Const: false, ConstValue: 0x0000, AliasOf: "", Stub: false, Fields: []Field{{Name: "VALID", Mask: 0x0001, Shift: 0, Desc: "a coherent record is present"}, {Name: "TRIG", Mask: 0x0002, Shift: 1, Desc: "a trigger was accepted this record"}, {Name: "DONE", Mask: 0x0004, Shift: 2, Desc: "post-trigger record complete (stack: the batch is complete, mirrors STATUS_B.STACK_DONE)"}, {Name: "OVERFLOW", Mask: 0x0008, Shift: 3, Desc: "stream ring overflowed (drain fell behind); sticky until GO"}, {Name: "ARMED", Mask: 0x0010, Shift: 4, Desc: "armed, waiting for a trigger"}}, Desc: "acquisition status (level)"},
	{Name: "TRIGPOS_LO", Sel: SelTrigposLo, Since: 2, Access: AccR, Pop: false, Strobe: false, Const: false, ConstValue: 0x0000, AliasOf: "", Stub: false, Fields: []Field{{Name: "FRAC", Mask: 0xffff, Shift: 0, Desc: "sub-sample trigger position, Q16 fraction (stack: the top log2 F bits select the phase bin)"}}, Desc: "trigger position, fractional word"},
	{Name: "TRIGPOS_HI", Sel: SelTrigposHi, Since: 2, Access: AccR, Pop: false, Strobe: false, Const: false, ConstValue: 0x0000, AliasOf: "", Stub: false, Fields: []Field{{Name: "IDX", Mask: 0x7fff, Shift: 0, Desc: "record index (word) of the trigger sample (ADDR_W bits); as built bit 15 = trig_half in single-channel mode"}}, Desc: "trigger position, index word"},
	{Name: "FILL", Sel: SelFill, Since: 2, Access: AccR, Pop: false, Strobe: false, Const: false, ConstValue: 0x0000, AliasOf: "", Stub: false, Fields: []Field{{Name: "COUNT", Mask: 0xffff, Shift: 0, Desc: "low 16 bits of wrote_count (stream: the live write pointer)"}}, Desc: "fill count"},
	{Name: "ACQ_CTRL", Sel: SelAcqCtrl, Since: 2, Access: AccRW, Pop: false, Strobe: false, Const: false, ConstValue: 0x0000, AliasOf: "", Stub: false, Fields: []Field{{Name: "ENC_EN", Mask: 0x0001, Shift: 0, Desc: "encode clock enable (all five pairs; 0 = converters static)"}, {Name: "ENC_RATE", Mask: 0x0006, Shift: 1, Desc: "encode rate: 0=12.5 MHz 1=50 MHz 2=100 MHz (IL5-100) 3=200 MHz (IL5-200)", Enum: []EnumValue{{"R12M5", 0, "12.5 MHz"}, {"R50M", 1, "50 MHz"}, {"R100M", 2, "100 MHz, the IL5-100 tier"}, {"R200M", 3, "200 MHz, the IL5-200 over-clock tier"}}}, {Name: "IL_EN", Mask: 0x0008, Shift: 3, Desc: "interleave enable; v2.2: stored, no effect on the dual-E1 datapath; v3.0+: a read-only mirror of IL_CTRL.IL_EN"}, {Name: "TRIG_HYST", Mask: 0x00f0, Shift: 4, Desc: "software trigger hysteresis in sample codes (0..15) around TRIG_LEVEL"}, {Name: "TRIG_SRC", Mask: 0x0100, Shift: 8, Desc: "trigger source: 0=CH1 1=CH2"}, {Name: "TRIG_SLOPE", Mask: 0x0200, Shift: 9, Desc: "trigger slope: 0=rising 1=falling"}, {Name: "PAIR_EN", Mask: 0x7c00, Shift: 10, Desc: "per-pair encode enable E1..E5 (bit 10 = E1); ANDed with ENC_EN (freeze probe)"}}, Desc: "acquisition control (reset 0x7c00: encode off, all pairs enabled)"},
	{Name: "TRIG_LEVEL", Sel: SelTrigLevel, Since: 2, Access: AccRW, Pop: false, Strobe: false, Const: false, ConstValue: 0x0000, AliasOf: "", Stub: false, Fields: []Field{{Name: "LEVEL", Mask: 0x00ff, Shift: 0, Desc: "trigger level in sample codes"}, {Name: "HW_SEL", Mask: 0x0100, Shift: 8, Desc: "1=use the A12 hardware comparator instead of the software compare"}}, Desc: "trigger level / comparator select"},
	{Name: "SNOOP_SEL", Sel: SelSnoopSel, Since: 2, Access: AccR, Pop: false, Strobe: false, Const: false, ConstValue: 0x0000, AliasOf: "", Stub: false, Fields: []Field{{Name: "SEL", Mask: 0x007f, Shift: 0, Desc: "the full 7-bit selector (A7..A1) of the last CS1 write"}, {Name: "A2", Mask: 0x0080, Shift: 7, Desc: "A2 pad (= GPMC A2 = SEL[1]) level sampled at that write"}, {Name: "B1", Mask: 0x0100, Shift: 8, Desc: "B1 pad (= GPMC A1 = SEL[0]) level sampled at that write"}, {Name: "COUNT", Mask: 0xfe00, Shift: 9, Desc: "CS1 write counter (wraps)"}}, Desc: "last CS1 write, selector side"},
	{Name: "SNOOP_DATA", Sel: SelSnoopData, Since: 2, Access: AccR, Pop: false, Strobe: false, Const: false, ConstValue: 0x0000, AliasOf: "", Stub: false, Fields: nil, Desc: "data word of the last CS1 write"},
	{Name: "DIAG_CTRL", Sel: SelDiagCtrl, Since: 2, Access: AccRW, Pop: false, Strobe: false, Const: false, ConstValue: 0x0000, AliasOf: "", Stub: false, Fields: []Field{{Name: "D2", Mask: 0x0001, Shift: 0, Desc: "D2 (nCSO) level; reset 0 (vendor idle posture)"}, {Name: "K2_EN", Mask: 0x0002, Shift: 1, Desc: "K2 50 MHz clock forward enable; reset 1"}, {Name: "BUS_DRV_EN", Mask: 0x0004, Shift: 2, Desc: "27-ball bus drive master enable (ANDs every DIAG BUS_OE bit); reset 0"}, {Name: "F2_SEL", Mask: 0x0018, Shift: 3, Desc: "F2 output: 0 = 0 (reset), 1 = 1; codes 2 (clk50) and 3 (clk100) are RETIRED and decode as 0 — they were the only free-running clock sources on an SRAM-clock candidate in the image, reachable from one 16-bit write, and every edge on F2/J2 now goes through the counted emitter (DIAG SRCLK_*)"}, {Name: "J2_SEL", Mask: 0x0060, Shift: 5, Desc: "J2 output: 0 = 0 (reset), 1 = 1; codes 2 and 3 RETIRED, see F2_SEL"}, {Name: "A11", Mask: 0x0080, Shift: 7, Desc: "A11 output level; reset 0"}, {Name: "F1", Mask: 0x0100, Shift: 8, Desc: "F1 output level; reset 1"}, {Name: "G1", Mask: 0x0200, Shift: 9, Desc: "G1 output level; reset 0"}, {Name: "G2", Mask: 0x0400, Shift: 10, Desc: "G2 output level; reset 0"}, {Name: "K1", Mask: 0x0800, Shift: 11, Desc: "K1 output level; reset 0"}, {Name: "LANE_GATE_RST", Mask: 0x1000, Shift: 12, Desc: "reset the lane ever-1/ever-0 flags (LANE_LVL)"}, {Name: "SNAP_CLK", Mask: 0x6000, Shift: 13, Desc: "snapshot clock select (v2.2: the 2048x16 snapshot RAM; retired in v3.0 with the snapshot on the delay line, reads 0 from then)"}, {Name: "SNAP_ARM", Mask: 0x8000, Shift: 15, Desc: "arm the snapshot"}}, Desc: "diagnostic output controls (reset 0x0102)"},
	{Name: "SNAP_REMAIN", Sel: SelSnapRemain, Since: 2, Access: AccR, Pop: false, Strobe: false, Const: false, ConstValue: 0x0000, AliasOf: "", Stub: false, Fields: []Field{{Name: "READY", Mask: 0x8000, Shift: 15, Desc: "1=snapshot complete"}, {Name: "REMAIN", Mask: 0x7fff, Shift: 0, Desc: "snapshot words remaining to pop"}}, Desc: "snapshot drain flow control"},
	{Name: "SNAP_POP", Sel: SelSnapPop, Since: 2, Access: AccR, Pop: true, Strobe: false, Const: false, ConstValue: 0x0000, AliasOf: "", Stub: false, Fields: nil, Desc: "snapshot word (pop-on-read; v3.0+: five words per delay-line row, SNAP_CTRL2)"},
	{Name: "MISC_RD", Sel: SelMiscRd, Since: 2, Access: AccR, Pop: false, Strobe: false, Const: false, ConstValue: 0x0000, AliasOf: "", Stub: false, Fields: []Field{{Name: "P6", Mask: 0x0001, Shift: 0, Desc: "P6 input (mirrors D2 through the MAX V)"}, {Name: "F3", Mask: 0x0002, Shift: 1, Desc: "F3 input level"}, {Name: "F5", Mask: 0x0004, Shift: 2, Desc: "F5 input level"}, {Name: "G5", Mask: 0x0008, Shift: 3, Desc: "G5 input level"}, {Name: "D3", Mask: 0x0010, Shift: 4, Desc: "D3 input level"}, {Name: "F7", Mask: 0x0020, Shift: 5, Desc: "F7 input level"}, {Name: "A2", Mask: 0x0040, Shift: 6, Desc: "A2 input level (GPMC A2)"}, {Name: "B1", Mask: 0x0080, Shift: 7, Desc: "B1 input level (GPMC A1)"}, {Name: "D1", Mask: 0x0100, Shift: 8, Desc: "D1 input level"}, {Name: "G2", Mask: 0x0200, Shift: 9, Desc: "the G2 level DIAG_CTRL asks for (G2 is a DDIO output, so the pad itself cannot be read back; equal to the pad whenever BUSGEN_AUX.G2 is 0)"}, {Name: "B10", Mask: 0x0400, Shift: 10, Desc: "B10 (nWE) level"}, {Name: "E6", Mask: 0x0800, Shift: 11, Desc: "E6 (nOE) level"}}, Desc: "miscellaneous pad readback"},
	{Name: "ENV_DATA", Sel: SelEnvData, Since: 2, Access: AccR, Pop: true, Strobe: false, Const: false, ConstValue: 0x0000, AliasOf: "", Stub: false, Fields: nil, Desc: "reserved (the stack readout goes through BURST); reads 0"},
	{Name: "DBG", Sel: SelDbg, Since: 2, Access: AccR, Pop: false, Strobe: false, Const: false, ConstValue: 0x0000, AliasOf: "", Stub: false, Fields: nil, Desc: "fabric FSM state for bring-up (layout per fpga/default/README.md)"},
	{Name: "IL_CTRL", Sel: SelIlCtrl, Since: 3, Access: AccRW, Pop: false, Strobe: false, Const: false, ConstValue: 0x0000, AliasOf: "", Stub: false, Fields: []Field{{Name: "IL_EN", Mask: 0x0001, Shift: 0, Desc: "interleave on (needs ENC_RATE = 2 + IL_RATE, else STATUS_B.IL_ACTIVE = 0); v3.0+: reads 0 in v2.2"}, {Name: "CAL_EN", Mask: 0x0002, Shift: 1, Desc: "fabric per-core offset/gain (CAL_OFF/CAL_GAIN) on; v3.0+: reads 0 in v2.2"}, {Name: "TSRC", Mask: 0x000c, Shift: 2, Desc: "test source substituted for the record word at the writer input: 0 ADC, 1 RAMP (word = k & 0xffff, +1 per word), 2 COLTAG ({col, row[7:0]} = {k mod ROW_COLS, (k / ROW_COLS) & 0xff}), 3 GLITCH (0xffff when k mod 512 == 0, else 0x0000); k = the writer's word index since GO (wraps with the ring in stream mode); the iface Go models (ModelTsrc) are the reference", Enum: []EnumValue{{"ADC", 0, "the converters"}, {"RAMP", 1, "ramp, +1 per word"}, {"COLTAG", 2, "column tag {col, row[7:0]}"}, {"GLITCH", 3, "0xffff in one word of every 512, else 0"}}}, {Name: "REDUCE_MODE", Mask: 0x0070, Shift: 4, Desc: "reduce unit mode (RUN.REDUCE): 0 RAW, 1 DECIM pick, 2 PEAK {min,max}, 3 BOXCAR8, 4 BOXCAR16 (06-TIERS §1.5); v3.0+: reads 0 in v2.2", Enum: []EnumValue{{"RAW", 0, "every sample"}, {"DECIM", 1, "{CH1[kD], CH2[kD]}"}, {"PEAK", 2, "{min1,min2} then {max1,max2} per D"}, {"BOXCAR8", 3, "{mean1, mean2} rounded to 8 bits per D"}, {"BOXCAR16", 4, "{mean1 Q8.8} then {mean2 Q8.8} per D"}}}, {Name: "IL_RATE", Mask: 0x0080, Shift: 7, Desc: "rate tier: 0 = IL5-100 (100 MHz encode, 2 ns, one row per two c0 cycles, column order E1,E3,E5,E2,E4; the reset value), 1 = IL5-200 (200 MHz, 1 ns, one row per cycle, column order E1..E5); v3.0+: reads 0 in v2.2", Enum: []EnumValue{{"IL5_100", 0, "500 MSa/s per channel"}, {"IL5_200", 1, "1 GSa/s per channel (over-clock)"}}}, {Name: "DIV_PH", Mask: 0x1f00, Shift: 8, Desc: "per-pair divider start phase for IL5-100: bit 8+k = pair E(k+1) one c_k cycle (5 ns) later; reset 0x0A00 (E2, E4) = the 2 ns lattice; ignored at IL5-200; change only with ENC_EN = 0; v3.0+: reads 0 in v2.2"}}, Desc: "interleave / test-source / reduce control; v2.2 implements TSRC on the dual-E1 datapath, the other fields read 0 (v3.0+)"},
	{Name: "DEC_RECIP", Sel: SelDecRecip, Since: 3, Access: AccRW, Pop: false, Strobe: false, Const: false, ConstValue: 0x0000, AliasOf: "", Stub: true, Fields: []Field{{Name: "RECIP", Mask: 0xffff, Shift: 0, Desc: "round(2^(16+DEC_PRE) / D), D = 2..65536 (iface.BoxcarParams; equals the design's round(2^16 / (D >> DEC_PRE)) wherever that is exact)"}}, Desc: "boxcar reciprocal: mean_Q8.8 = ((sum >> DEC_PRE) * RECIP) >> 8 (06-TIERS §1.5); v3.0+: reads 0 in v2.2"},
	{Name: "DEC_PRE", Sel: SelDecPre, Since: 3, Access: AccRW, Pop: false, Strobe: false, Const: false, ConstValue: 0x0000, AliasOf: "", Stub: true, Fields: []Field{{Name: "PRE", Mask: 0x001f, Shift: 0, Desc: "max(0, ceil(log2 D) - 8)"}}, Desc: "boxcar pre-shift; v3.0+: reads 0 in v2.2"},
	{Name: "DRAIN_START", Sel: SelDrainStart, Since: 3, Access: AccRW, Pop: false, Strobe: false, Const: false, ConstValue: 0x0000, AliasOf: "", Stub: false, Fields: []Field{{Name: "IDX", Mask: 0x7fff, Shift: 0, Desc: "first logical word of the drain window (0 = the record start)"}}, Desc: "drain window start; latched at DONE and at OP_REWIND"},
	{Name: "DRAIN_LEN", Sel: SelDrainLen, Since: 3, Access: AccRW, Pop: false, Strobe: false, Const: false, ConstValue: 0x0000, AliasOf: "", Stub: false, Fields: []Field{{Name: "LEN", Mask: 0xffff, Shift: 0, Desc: "words to drain (0 = to the record end / the full stack readout)"}}, Desc: "drain window length; latched with DRAIN_START"},
	{Name: "DRAIN_STAT", Sel: SelDrainStat, Since: 3, Access: AccR, Pop: false, Strobe: false, Const: false, ConstValue: 0x0000, AliasOf: "", Stub: false, Fields: []Field{{Name: "POPS", Mask: 0xffff, Shift: 0, Desc: "BURST/BURST_ALIAS pops since GO / REWIND (wraps)"}}, Desc: "drain statistics — the pointer-delta ground truth for rung R1"},
	{Name: "POP_MON", Sel: SelPopMon, Since: 3, Access: AccR, Pop: false, Strobe: false, Const: false, ConstValue: 0x0000, AliasOf: "", Stub: false, Fields: []Field{{Name: "MIN_GAP", Mask: 0x00ff, Shift: 0, Desc: "shortest nOE-rise-to-nOE-rise gap between two pops, in clk cycles, since GO (saturating at 255)"}, {Name: "UNDERRUN", Mask: 0xff00, Shift: 8, Desc: "pops that found no word (the last word was returned), since GO (sticky, saturating at 255)"}}, Desc: "pop monitor"},
	{Name: "STACK_N", Sel: SelStackN, Since: 3, Access: AccRW, Pop: false, Strobe: false, Const: false, ConstValue: 0x0000, AliasOf: "", Stub: true, Fields: []Field{{Name: "N", Mask: 0x07ff, Shift: 0, Desc: "records per batch 1..STACK_N_MAX (0 = STACK_N_MAX)"}}, Desc: "stack batch size; v3.0+: reads 0 in v2.2"},
	{Name: "STACK_CTRL", Sel: SelStackCtrl, Since: 3, Access: AccRW, Pop: false, Strobe: false, Const: false, ConstValue: 0x0000, AliasOf: "", Stub: true, Fields: []Field{{Name: "PHASE_BINS", Mask: 0x0003, Shift: 0, Desc: "log2 F: phase bins per sample, F in {1,2,4,8}; bins per channel = REC_DEPTH/2/F"}, {Name: "SHIFT", Mask: 0x000c, Shift: 2, Desc: "readout shift: word = (sum >> SHIFT)[15:0]; 0/1/2 for N <= 256/512/1024"}, {Name: "HOLDOFF", Mask: 0xfff0, Shift: 4, Desc: "trigger holdoff after a window, in rows x 16"}}, Desc: "stack geometry, readout shift, holdoff; v3.0+: reads 0 in v2.2"},
	{Name: "STACK_CNT", Sel: SelStackCnt, Since: 3, Access: AccR, Pop: false, Strobe: false, Const: false, ConstValue: 0x0000, AliasOf: "", Stub: true, Fields: []Field{{Name: "RECORDS", Mask: 0x07ff, Shift: 0, Desc: "records accumulated so far in the current/last batch"}, {Name: "PHASE_LAST", Mask: 0x3800, Shift: 11, Desc: "phase bin of the last accepted record"}}, Desc: "stack progress; v3.0+: reads 0 in v2.2"},
	{Name: "STACK_PRE", Sel: SelStackPre, Since: 3, Access: AccRW, Pop: false, Strobe: false, Const: false, ConstValue: 0x0000, AliasOf: "", Stub: true, Fields: []Field{{Name: "ROWS", Mask: 0x01ff, Shift: 0, Desc: "pre-trigger rows of the stack window (<= DLINE_ROWS - 64 = 448)"}}, Desc: "stack window pre-trigger; v3.0+: reads 0 in v2.2"},
	{Name: "STACK_LEN", Sel: SelStackLen, Since: 3, Access: AccRW, Pop: false, Strobe: false, Const: false, ConstValue: 0x0000, AliasOf: "", Stub: true, Fields: []Field{{Name: "ROWS", Mask: 0x0fff, Shift: 0, Desc: "rows per stack window (<= ROWS/2/F)"}}, Desc: "stack window length; v3.0+: reads 0 in v2.2"},
	{Name: "STATUS_B", Sel: SelStatusB, Since: 3, Access: AccR, Pop: false, Strobe: false, Const: false, ConstValue: 0x0000, AliasOf: "", Stub: true, Fields: []Field{{Name: "IL_ACTIVE", Mask: 0x0001, Shift: 0, Desc: "interleave running (IL_EN and the matching ENC_RATE)"}, {Name: "STACK_BUSY", Mask: 0x0002, Shift: 1, Desc: "a stack batch is accumulating"}, {Name: "STACK_DONE", Mask: 0x0004, Shift: 2, Desc: "the batch is complete (mirrored into STATUS_A.DONE)"}, {Name: "FIFO_EMPTY", Mask: 0x0008, Shift: 3, Desc: "the reader FIFO holds no word"}, {Name: "STEP_BUSY", Mask: 0x00f0, Shift: 4, Desc: "phase-step engine busy per counter c1..c4 (bit 4 = c1)"}, {Name: "STEP_ERR", Mask: 0x0100, Shift: 8, Desc: "a step without phasedone (sticky)"}, {Name: "CAL_SAT", Mask: 0x0200, Shift: 9, Desc: "the CAL stage saturated (any core, sticky per GO)"}}, Desc: "tier status; v3.0+: reads 0 in v2.2"},
	{Name: "EYE_CTRL", Sel: SelEyeCtrl, Since: 3, Access: AccRW, Pop: false, Strobe: false, Const: false, ConstValue: 0x0000, AliasOf: "", Stub: true, Fields: []Field{{Name: "CORE", Mask: 0x000f, Shift: 0, Desc: "core to watch, 0..9 = 2*pair + ch"}, {Name: "CENTRE", Mask: 0x0ff0, Shift: 4, Desc: "expected code"}, {Name: "TOL", Mask: 0x7000, Shift: 12, Desc: "glitch = |code - CENTRE| > 2^TOL"}, {Name: "EN", Mask: 0x8000, Shift: 15, Desc: "eye monitor enable"}}, Desc: "eye monitor control; v3.0+: reads 0 in v2.2"},
	{Name: "EYE_CNT", Sel: SelEyeCnt, Since: 3, Access: AccR, Pop: false, Strobe: false, Const: false, ConstValue: 0x0000, AliasOf: "", Stub: true, Fields: []Field{{Name: "COUNT", Mask: 0xffff, Shift: 0, Desc: "glitches over the last 65536 rows (windowed like LANE_TOG, saturating)"}}, Desc: "eye monitor count; v3.0+: reads 0 in v2.2"},
	{Name: "DBG2", Sel: SelDbg2, Since: 3, Access: AccR, Pop: false, Strobe: false, Const: false, ConstValue: 0x0000, AliasOf: "", Stub: true, Fields: []Field{{Name: "STEPS", Mask: 0x00ff, Shift: 0, Desc: "phase steps applied on the last stepped counter"}, {Name: "CSEL", Mask: 0x0700, Shift: 8, Desc: "which counter was stepped last"}, {Name: "BUSY", Mask: 0x0800, Shift: 11, Desc: "the step engine is busy"}, {Name: "ERR", Mask: 0x1000, Shift: 12, Desc: "the last step reported no phasedone"}}, Desc: "phase-step engine debug; v3.0+: reads 0 in v2.2"},
}

var undecoded = []uint16{0x21, 0x57}

// ---- word-format models ----

// Tier is an interleave tier: the sample spacing and the pair that fills each
// column of a row (06-TIERS §1.1 table; column order E1,E3,E5,E2,E4 at IL5-100,
// §1.2.2).
type Tier struct {
	Name   string
	TickNs float64        // sample spacing of one channel
	Cols   [RowCols]uint8 // Cols[c] = pair (0 = E1 .. 4 = E5) that samples column c
}

var (
	// TierDualE1 is the v2.1 datapath: pair E1 fills every column, 5 ns x DECIM
	// (use Decimated(D) for the programmed DECIM).
	TierDualE1 = Tier{Name: "dual-E1", TickNs: 5, Cols: [RowCols]uint8{0, 0, 0, 0, 0}}
	// TierIL5x100 is the shipping tier: 100 MHz encode, 2 ns lattice, 500 MSa/s.
	TierIL5x100 = Tier{Name: "IL5-100", TickNs: 2, Cols: [RowCols]uint8{0, 2, 4, 1, 3}}
	// TierIL5x200 is the over-clock tier: 200 MHz encode, 1 ns lattice, 1 GSa/s.
	TierIL5x200 = Tier{Name: "IL5-200", TickNs: 1, Cols: [RowCols]uint8{0, 1, 2, 3, 4}}
)

// Sequence is a modelled drain: the words the fabric emits in pop order and
// their time base. Group consecutive words share one time step (1 for
// RECORD / DECIM / BOXCAR8, 2 for PEAK / BOXCAR16 whose two words describe the
// same D samples); StepNs is the spacing of steps. Stack sequences are
// addressed (row, phase, column) and use StackParams.TimeNs instead.
type Sequence struct {
	Tier   Tier
	Words  []uint16
	Group  int
	StepNs float64
	Stack  *StackParams // set for ModelStack output
}

// ---- RECORD -------------------------------------------------------------------

// ---- TSRC test sources (IL_CTRL.TSRC) ----------------------------------------------

// TsrcGlitchPeriod is the spacing of the GLITCH source's non-zero word.
const TsrcGlitchPeriod = 512

// ---- REDUCE (IL_CTRL.REDUCE_MODE, D = DECIM) ---------------------------------------

// BoxcarMaxD is the largest block length the 24-bit sum of the reduce unit holds
// (65536 x 255 < 2^24).
const BoxcarMaxD = 65536

// ---- STACK (RUN.STACK, 06-TIERS §1.4) --------------------------------------------------

// StackParams is the batch geometry: STACK_CTRL.PHASE_BINS (log2 F), STACK_CTRL.SHIFT
// and STACK_LEN (rows per window).
type StackParams struct {
	PhaseBins uint8 // log2 F, F in {1, 2, 4, 8}
	Shift     uint8 // readout shift, 0..3
	Rows      uint  // window rows (STACK_LEN)
}

// StackRecord is one accepted record of a batch: its phase bin and the window
// the delay line delivered, Rows*ROW_COLS samples per channel in time order.
type StackRecord struct {
	Phase    uint8
	CH1, CH2 []uint8
}
