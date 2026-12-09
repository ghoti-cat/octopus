package engine

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/ghoti-cat/octopus/internal/store"
)

// Reorganization strategies reported in ReorganizePlan.Strategy.
const (
	StrategyNone             = "none"
	StrategyZeroIO           = "zero_io_reclaim"
	StrategyAppendToWritable = "append_to_writable"
	StrategyPackToBlank      = "pack_to_blank"
	StrategyStageMinSource   = "stage_min_source"
)

// minGainFraction is the minimum reclaimed capacity, as a fraction of one
// tape, that justifies moving data when no whole tape is freed.
const minGainFraction = 0.2

// ReorganizePlan is the dry-run result of PlanReorganize.
type ReorganizePlan struct {
	PoolID                  string   `json:"pool_id"`
	PoolName                string   `json:"pool_name"`
	CanReorganize           bool     `json:"can_reorganize"`
	Strategy                string   `json:"strategy"`
	ZeroIOTapes             []string `json:"zero_io_tapes"`
	SourceTapes             []string `json:"source_tapes"`
	TargetTapes             []string `json:"target_tapes"`
	EstimatedBytesToMove    int64    `json:"estimated_bytes_to_move"`
	EstimatedBytesReclaimed int64    `json:"estimated_bytes_reclaimed"`
	BlankTapesFreed         int      `json:"blank_tapes_freed"`
	ProposedPoolSeq         []string `json:"proposed_pool_seq"`

	// destinations lists the initial destination tapes in fill order.
	destinations []string
}

// tapeInfo is a pool tape annotated for planning.
type tapeInfo struct {
	t store.Tape
	// usable reports an online, healthy cartridge readable by some drive.
	usable bool
	// liveFrags counts live fragments; reclaimable excludes their headers.
	liveFrags   int
	reclaimable int64
	oldest      time.Time
}

func (ti *tapeInfo) hasData() bool { return ti.t.LiveBytes > 0 || ti.liveFrags > 0 }

// footprint is the tape space live data needs when rewritten.
func (ti *tapeInfo) footprint() int64 {
	return ti.t.LiveBytes + int64(ti.liveFrags)*store.FragmentOverheadBytes
}

func (ti *tapeInfo) free() int64 { return max(0, ti.t.CapacityBytes-ti.t.UsedBytes) }

// PlanReorganize computes a minimum-movement plan reclaiming dead space from
// soft-deleted files in a pool. With force, every tape holding dead space is
// evacuated regardless of the benefit threshold.
func (e *Engine) PlanReorganize(ctx context.Context, poolID string, force bool) (ReorganizePlan, error) {
	pool, err := e.store.GetPool(ctx, poolID)
	if err != nil {
		return ReorganizePlan{}, err
	}
	infos, err := e.loadTapeInfos(ctx, pool.ID)
	if err != nil {
		return ReorganizePlan{}, err
	}
	return planReorganize(pool, infos, force), nil
}

func (e *Engine) loadTapeInfos(ctx context.Context, poolID string) ([]*tapeInfo, error) {
	tapes, err := e.store.ListPoolTapes(ctx, poolID)
	if err != nil {
		return nil, err
	}
	infos := make([]*tapeInfo, 0, len(tapes))
	for _, t := range tapes {
		frags, err := e.store.ListLiveFragmentsOnTape(ctx, t.VolumeTag)
		if err != nil {
			return nil, err
		}
		ti := &tapeInfo{t: t, liveFrags: len(frags), usable: t.Available && e.sched.hasCompatibleDrive(t.MediaType)}
		for _, f := range frags {
			if ti.oldest.IsZero() || f.File.CreatedAt.Before(ti.oldest) {
				ti.oldest = f.File.CreatedAt
			}
		}
		ti.reclaimable = max(0, t.UsedBytes-ti.footprint())
		infos = append(infos, ti)
	}
	return infos, nil
}

// tapeGroups partitions usable pool tapes for planning.
type tapeGroups struct {
	zero, cands, writable, blanks []*tapeInfo
}

func groupTapes(infos []*tapeInfo) tapeGroups {
	var g tapeGroups
	for _, ti := range infos {
		switch {
		case !ti.usable:
		case !ti.hasData() && ti.t.UsedBytes > 0:
			g.zero = append(g.zero, ti)
		case !ti.hasData():
			g.blanks = append(g.blanks, ti)
		case ti.reclaimable > 0:
			g.cands = append(g.cands, ti)
		case ti.t.Status == store.TapeStatusWritable:
			g.writable = append(g.writable, ti)
		}
	}
	return g
}

func strategyFor(g tapeGroups, sources int, destinations int) string {
	switch {
	case sources > 0 && len(g.writable) > 0:
		return StrategyAppendToWritable
	case sources > 0 && destinations > 0:
		return StrategyPackToBlank
	case sources > 0:
		return StrategyStageMinSource
	case len(g.zero) > 0:
		return StrategyZeroIO
	}
	return StrategyNone
}

// planReorganize is the pure planning algorithm over annotated pool tapes.
func planReorganize(pool store.Pool, infos []*tapeInfo, force bool) ReorganizePlan {
	plan := ReorganizePlan{
		PoolID: pool.ID, PoolName: pool.Name,
		ZeroIOTapes: []string{}, SourceTapes: []string{}, TargetTapes: []string{},
	}
	g := groupTapes(infos)
	sources := selectSources(g.cands, g.writable, averageCapacity(infos), force)
	slices.SortStableFunc(sources, func(a, b *tapeInfo) int { return cmp.Compare(a.t.LiveBytes, b.t.LiveBytes) })

	for _, ti := range g.zero {
		plan.ZeroIOTapes = append(plan.ZeroIOTapes, ti.t.VolumeTag)
		plan.EstimatedBytesReclaimed += ti.t.UsedBytes
	}
	for _, ti := range sources {
		plan.SourceTapes = append(plan.SourceTapes, ti.t.VolumeTag)
		plan.EstimatedBytesToMove += ti.t.LiveBytes
		plan.EstimatedBytesReclaimed += ti.reclaimable
	}
	for _, ti := range slices.Concat(g.writable, g.blanks, g.zero) {
		plan.destinations = append(plan.destinations, ti.t.VolumeTag)
	}
	plan.Strategy = strategyFor(g, len(sources), len(plan.destinations))
	plan.CanReorganize = plan.Strategy != StrategyNone
	sim := simulatePacking(infos, plan.destinations, sources)
	plan.TargetTapes = append(plan.TargetTapes, sim.targets...)
	plan.BlankTapesFreed = max(0, countBlank(sim.states)-len(g.blanks))
	plan.ProposedPoolSeq = orderPoolSeq(sim.states, sim.active)
	return plan
}

// selectSources greedily picks fragmented tapes ranked by dead/live ratio
// until moving them frees a whole tape or reclaims minGainFraction of a tape,
// then keeps extending while each addition frees another whole tape.
func selectSources(cands, writable []*tapeInfo, tapeCap int64, force bool) []*tapeInfo {
	ranked := slices.Clone(cands)
	slices.SortStableFunc(ranked, func(a, b *tapeInfo) int {
		// a.dead/a.live > b.dead/b.live  <=>  a.dead*b.live > b.dead*a.live
		return cmp.Compare(float64(b.reclaimable)*float64(a.t.LiveBytes), float64(a.reclaimable)*float64(b.t.LiveBytes))
	})
	if force {
		return ranked
	}
	var tail int64
	for _, ti := range writable {
		tail += ti.free()
	}
	freed := func(sel []*tapeInfo) int {
		var need int64
		for _, ti := range sel {
			need += ti.footprint()
		}
		overflow := max(0, need-tail)
		consumed := int((overflow + tapeCap - 1) / max(tapeCap, 1))
		return len(sel) - consumed
	}
	var reclaimed int64
	for i, ti := range ranked {
		reclaimed += ti.reclaimable
		sel := ranked[:i+1]
		if freed(sel) < 1 && float64(reclaimed) < minGainFraction*float64(tapeCap) {
			continue
		}
		for j := i + 1; j < len(ranked) && freed(ranked[:j+1]) > freed(sel); j++ {
			sel = ranked[:j+1]
		}
		return sel
	}
	return nil
}

func averageCapacity(infos []*tapeInfo) int64 {
	var total, n int64
	for _, ti := range infos {
		if ti.t.CapacityBytes > 0 {
			total += ti.t.CapacityBytes
			n++
		}
	}
	if n == 0 {
		return 1
	}
	return total / n
}

// seqState is the predicted post-reorganization state of one pool tape.
type seqState struct {
	tag     string
	seq     int
	status  string
	hasData bool
	oldest  time.Time
}

type packingResult struct {
	states  []seqState
	targets []string
	active  string
}

// destSlot is a destination tape with remaining free bytes in the simulation.
type destSlot struct {
	free   int64
	state  *seqState
	filled bool
}

func tapeStoredStatus(t store.Tape) string {
	if t.StoredStatus != "" {
		return t.StoredStatus
	}
	return t.Status
}

// simulatePacking predicts destination usage at byte granularity: sources
// (in execution order) are appended to the destination queue, every
// evacuated source becomes the next rolling destination, and with no initial
// destination the first source is staged and rewritten in place.
func simulatePacking(infos []*tapeInfo, destinations []string, sources []*tapeInfo) packingResult {
	states := make([]seqState, len(infos))
	byTag := make(map[string]*seqState, len(infos))
	info := make(map[string]*tapeInfo, len(infos))
	for i, ti := range infos {
		status := tapeStoredStatus(ti.t)
		if !ti.hasData() && ti.usable {
			status = store.TapeStatusBlank
		}
		states[i] = seqState{tag: ti.t.VolumeTag, seq: ti.t.PoolSeq, status: status, hasData: ti.hasData(), oldest: ti.oldest}
		byTag[ti.t.VolumeTag] = &states[i]
		info[ti.t.VolumeTag] = ti
	}
	queue := make([]*destSlot, 0, len(destinations)+len(sources))
	for _, tag := range destinations {
		ti := info[tag]
		free := ti.free()
		if !ti.hasData() {
			free = ti.t.CapacityBytes
		}
		queue = append(queue, &destSlot{free: free, state: byTag[tag]})
	}
	res := packingResult{states: states}
	sim := &packer{byTag: byTag, queue: queue, res: &res}
	staged := len(queue) == 0 && len(sources) > 0
	for i, src := range sources {
		if i == 0 && staged {
			sim.evacuate(src) // staged T_min becomes the first destination
		}
		sim.pack(src)
		if i > 0 || !staged {
			sim.evacuate(src)
		}
	}
	if st, ok := byTag[res.active]; ok && st.status != store.TapeStatusWritable {
		res.active = ""
	}
	return res
}

// packer is the destination-queue state of simulatePacking.
type packer struct {
	byTag map[string]*seqState
	queue []*destSlot
	res   *packingResult
}

// evacuate turns a source into a blank rolling destination.
func (p *packer) evacuate(ti *tapeInfo) {
	st := p.byTag[ti.t.VolumeTag]
	st.hasData, st.status, st.oldest = false, store.TapeStatusBlank, time.Time{}
	p.queue = append(p.queue, &destSlot{free: ti.t.CapacityBytes, state: st})
}

// pack appends the source's live footprint to the destination queue.
func (p *packer) pack(src *tapeInfo) {
	need := src.footprint()
	for need > 0 && len(p.queue) > 0 {
		d := p.queue[0]
		put := min(need, d.free)
		need -= put
		d.free -= put
		if put > 0 {
			p.fill(d, src)
		}
		if d.free <= store.FragmentOverheadBytes {
			d.state.status = store.TapeStatusFull
			p.queue = p.queue[1:]
		}
	}
}

func (p *packer) fill(d *destSlot, src *tapeInfo) {
	if !d.filled {
		d.filled = true
		p.res.targets = append(p.res.targets, d.state.tag)
	}
	if !d.state.hasData || src.oldest.Before(d.state.oldest) {
		d.state.oldest = src.oldest
	}
	d.state.hasData = true
	d.state.status = store.TapeStatusWritable
	p.res.active = d.state.tag
}

// countBlank counts usable tapes that are (or will be) blank.
func countBlank(states []seqState) int {
	n := 0
	for _, s := range states {
		if s.status == store.TapeStatusBlank {
			n++
		}
	}
	return n
}

// orderPoolSeq orders tapes holding data (full and untouched) by their oldest
// live file to preserve FIFO order, then the active writable tape followed by
// other writable tapes, then blank tapes. seqState.status must hold the
// persisted StoredStatus so empty offline tapes sort as blank rather than
// jumping ahead of populated tapes via a zero oldest timestamp.
func orderPoolSeq(states []seqState, active string) []string {
	rank := func(s seqState) int {
		switch {
		case s.status == store.TapeStatusBlank || (!s.hasData && s.status != store.TapeStatusDamaged):
			return 3
		case s.status == store.TapeStatusWritable && s.tag == active:
			return 1
		case s.status == store.TapeStatusWritable:
			return 2
		default:
			return 0
		}
	}
	sorted := slices.Clone(states)
	slices.SortStableFunc(sorted, func(a, b seqState) int {
		if c := cmp.Compare(rank(a), rank(b)); c != 0 {
			return c
		}
		if rank(a) == 0 {
			if a.oldest.IsZero() != b.oldest.IsZero() {
				if a.oldest.IsZero() {
					return 1
				}
				return -1
			}
			if c := a.oldest.Compare(b.oldest); c != 0 {
				return c
			}
		}
		return cmp.Compare(a.seq, b.seq)
	})
	out := make([]string, len(sorted))
	for i, s := range sorted {
		out[i] = s.tag
	}
	return out
}
