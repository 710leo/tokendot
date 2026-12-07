package store

import (
	"cmp"
	"context"
	"database/sql"
	"slices"

	"github.com/710leo/tokendot/internal/model"
)

// The parameters of the upload estimate.
const (
	// uploadHitTokens: below this many input and cache write tokens the cache
	// answered the request, so the server read little that was new.
	uploadHitTokens = 3000
	// Small requests are the baseline; large ones make the estimate; the
	// extra wait is summed over requests of at least uploadWaitBytes.
	uploadSmallBytes = 500_000
	uploadBigBytes   = 2_000_000
	uploadWaitBytes  = 1_000_000
	// A baseline needs this many small requests; an estimate this many large
	// requests from at least uploadMinSlots stretches of uploadSlotMS, so one
	// burst of retries cannot make it.
	uploadMinBaseline = 10
	uploadMinBig      = 5
	uploadMinSlots    = 2
	uploadSlotMS      = 10 * 60 * 1000
	// uploadSlowSecPerMB is about 15 Mbps; uploadFastSecPerMB about 30 Mbps,
	// below which the wait is lost in the first token's own spread.
	uploadSlowSecPerMB = 0.53
	uploadFastSecPerMB = 0.27
	uploadSlowRatio    = 2.0
	uploadGenRatio     = 0.8
	// uploadOverallSlow: small requests this many times slower than in the
	// reference period make the period slow overall.
	uploadOverallSlow = 1.5
	uploadWideSpread  = 3.0
	// uploadCtxMSPer100k is the most a longer context was seen to add to the
	// first token, per 100k tokens; the slow state allows for it.
	uploadCtxMSPer100k = 600.0
	uploadLongContext  = 1.5
	uploadReferenceMS  = 14 * 24 * hourMS
	uploadMaxSessions  = 5
)

type uploadRow struct {
	ts      int64
	session string
	turn    string
	model   string
	key     string // model and effort
	ttft    int64
	hasTTFT bool
	hit     bool
	ctx     int64
	body    int64
	image   int64
	hasBody bool
	gen     float64
	hasGen  bool
}

func (r *uploadRow) small() bool {
	return r.hit && r.hasTTFT && r.hasBody && r.body < uploadSmallBytes
}

// UploadStats returns the upload-time block for [from, to).
func (s *Store) UploadStats(ctx context.Context, q StatsQuery) (UploadStats, error) {
	bs, err := statsBuckets(q)
	if err != nil {
		return UploadStats{}, err
	}
	n := len(bs)
	out := UploadStats{
		Series:   UploadSeries{Buckets: bs, SecPerMB: make([]*float64, n), Big: make([]int64, n), Slow: make([]bool, n)},
		Bins:     make([]UploadBin, len(UploadBins)),
		Sessions: []UploadSession{},
	}
	for i, lo := range UploadBins {
		out.Bins[i].Min = lo
		if i+1 < len(UploadBins) {
			out.Bins[i].Max = UploadBins[i+1]
		}
	}
	if q.Agent != "" && q.Agent != model.AgentClaudeCode {
		out.State, out.NAReason = UploadNA, UploadNAAgent
		return out, nil
	}

	prevFrom := previous(q.Filter).From
	refFrom := max(q.From-uploadReferenceMS, 1)
	sc := scope{Filter: q.Filter}
	sc.From = min(prevFrom, refFrom)
	w, args := where(sc, requestFilter, successful, "r.agent = '"+model.AgentClaudeCode+"'")
	var cur, prev, ref []uploadRow
	err = s.each(ctx, `SELECT r.ts, r.session_id, COALESCE(r.turn_id, ''), r.model, COALESCE(r.effort, ''), r.ttft_ms,
			r.input_tokens, r.cache_read_tokens, r.cache_write_tokens, r.body_bytes, r.image_bytes, r.gen_tokens, r.gen_ms
		FROM requests r`+sessionJoin(sc, "", "r")+w, args, func(scan func(...any) error) error {
		var r uploadRow
		var effort string
		var input, read, write int64
		var ttft, body, image, genTokens, genMS sql.NullInt64
		if err := scan(&r.ts, &r.session, &r.turn, &r.model, &effort, &ttft, &input, &read, &write, &body, &image, &genTokens, &genMS); err != nil {
			return err
		}
		r.key = r.model + "\x00" + effort
		r.ttft, r.hasTTFT = ttft.Int64, ttft.Valid
		r.hit = input+write < uploadHitTokens
		r.ctx = input + read + write
		r.body, r.image, r.hasBody = body.Int64, image.Int64, body.Valid
		if genTokens.Valid && genMS.Valid && genMS.Int64 > 0 {
			r.gen, r.hasGen = float64(genTokens.Int64)*1000/float64(genMS.Int64), true
		}
		if r.ts >= q.From {
			cur = append(cur, r)
		} else {
			if r.ts >= prevFrom {
				prev = append(prev, r)
			}
			if r.ts >= refFrom {
				ref = append(ref, r)
			}
		}
		return nil
	})
	if err != nil {
		return UploadStats{}, err
	}

	for i := range cur {
		r := &cur[i]
		out.Coverage.Requests++
		if r.hasTTFT {
			out.Coverage.WithTTFT++
			if r.hasBody {
				out.Coverage.WithBody++
			}
		}
	}
	uploadBins(cur, out.Bins)
	if !slices.ContainsFunc(cur, func(r uploadRow) bool { return r.hasBody }) {
		out.State, out.NAReason = UploadNA, UploadNANoBody
		return out, nil
	}

	bucketOf := func(ts int64) int { return bucketIndex(bs, ts) }
	e := estimateUpload(cur, newBaselines(cur, bucketOf), bucketOf, n)
	out.Big = int64(len(e.secs))
	out.ExtraWaitMS = e.extra
	if len(e.secs) > 0 {
		slices.Sort(e.secs)
		qs := UploadQuantiles{P25: max(0, quantile(e.secs, 0.25)), P50: max(0, quantile(e.secs, 0.5)), P75: max(0, quantile(e.secs, 0.75))}
		out.SecPerMB = &qs
		c := max(0, *medianFloat(e.cons))
		out.SecPerMBConservative = &c
		if qs.P50 >= uploadFastSecPerMB {
			v := 8 / qs.P50
			out.Mbps = &v
		}
		out.Wide = (qs.P25 > 0 && qs.P75/qs.P25 > uploadWideSpread) || (qs.P25 < 0.1 && qs.P75 > 0.5)
		out.LongContext = e.longCtx*2 > len(e.secs)
	}
	out.TTFTRatio = medianFloat(e.ratios)
	out.GenRatio = medianFloat(e.genRatios)

	// Whether small requests were slow overall, against the 14 days before.
	refSmall := smallByKey(ref)
	key, curMed, refMed := dominant(smallByKey(cur), refSmall)
	out.SmallTTFTMS, out.ReferenceTTFTMS = curMed, refMed
	overallSlow := key != "" && float64(*curMed) >= uploadOverallSlow*float64(*refMed)

	for i, xs := range e.perBucket {
		out.Series.Big[i] = int64(len(xs))
		if len(xs) >= uploadMinBig {
			v := max(0, *medianFloat(xs))
			out.Series.SecPerMB[i] = &v
		}
	}
	perBucket := make([][]uploadRow, n)
	for _, r := range cur {
		if r.small() {
			i := bucketOf(r.ts)
			perBucket[i] = append(perBucket[i], r)
		}
	}
	for i, rs := range perBucket {
		if k, c, r := dominant(smallByKey(rs), refSmall); k != "" && float64(*c) >= uploadOverallSlow*float64(*r) {
			out.Series.Slow[i], out.Series.SecPerMB[i] = true, nil
		}
	}

	// The previous period is compared only when its small requests were not
	// slow overall too, against the same reference.
	p := estimateUpload(prev, newBaselines(prev, nil), nil, 0)
	out.Previous.Big = int64(len(p.secs))
	k, c, r := dominant(smallByKey(prev), refSmall)
	if prevSlow := k != "" && float64(*c) >= uploadOverallSlow*float64(*r); len(p.secs) >= uploadMinBig && !prevSlow {
		v := max(0, *medianFloat(p.secs))
		out.Previous.SecPerMB = &v
	}

	switch {
	case len(e.secs) < uploadMinBig || len(e.slots) < uploadMinSlots:
		out.State = UploadFew
	case overallSlow:
		out.State = UploadOverallSlow
	case *out.SecPerMBConservative >= uploadSlowSecPerMB && out.TTFTRatio != nil && *out.TTFTRatio >= uploadSlowRatio &&
		out.GenRatio != nil && *out.GenRatio >= uploadGenRatio:
		out.State = UploadSlow
	default:
		out.State = UploadNormal
	}

	if out.Sessions, err = s.uploadSessions(ctx, cur, e.sessions); err != nil {
		return UploadStats{}, err
	}
	return out, nil
}

// baseGroup is the small requests a large one is compared with.
type baseGroup struct {
	ttft   []int64
	ctx    []int64
	gen    []float64
	maxCtx int64

	settled         bool
	ttftMed, ctxMed int64
	genMed          *float64
}

func (g *baseGroup) add(r *uploadRow) {
	g.ttft = append(g.ttft, r.ttft)
	g.ctx = append(g.ctx, r.ctx)
	g.maxCtx = max(g.maxCtx, r.ctx)
	if r.hasGen {
		g.gen = append(g.gen, r.gen)
	}
}

func (g *baseGroup) settle() *baseGroup {
	if !g.settled {
		g.settled = true
		g.ttftMed, g.ctxMed = *median(g.ttft), *median(g.ctx)
		if len(g.gen) >= uploadMinBaseline {
			g.genMed = medianFloat(g.gen)
		}
	}
	return g
}

type bucketKey struct {
	bucket int
	key    string
}

// baselines groups the small requests by bucket, model and effort, then by
// model and effort over the period, then by model over the period.
type baselines struct {
	byBucket map[bucketKey]*baseGroup
	byKey    map[string]*baseGroup
	byModel  map[string]*baseGroup
}

// newBaselines groups the small requests of rows; bucket is nil when only the
// period counts.
func newBaselines(rows []uploadRow, bucket func(int64) int) *baselines {
	bl := &baselines{byBucket: map[bucketKey]*baseGroup{}, byKey: map[string]*baseGroup{}, byModel: map[string]*baseGroup{}}
	group := func(m map[string]*baseGroup, k string) *baseGroup {
		g := m[k]
		if g == nil {
			g = &baseGroup{}
			m[k] = g
		}
		return g
	}
	for i := range rows {
		r := &rows[i]
		if !r.small() {
			continue
		}
		if bucket != nil {
			k := bucketKey{bucket(r.ts), r.key}
			g := bl.byBucket[k]
			if g == nil {
				g = &baseGroup{}
				bl.byBucket[k] = g
			}
			g.add(r)
		}
		group(bl.byKey, r.key).add(r)
		group(bl.byModel, r.model).add(r)
	}
	return bl
}

// of returns the baseline of a request in bucket b (-1 for none), nil when no
// group has enough small requests.
func (bl *baselines) of(r *uploadRow, b int) *baseGroup {
	if g := bl.byBucket[bucketKey{b, r.key}]; b >= 0 && g != nil && len(g.ttft) >= uploadMinBaseline {
		return g.settle()
	}
	if g := bl.byKey[r.key]; g != nil && len(g.ttft) >= uploadMinBaseline {
		return g.settle()
	}
	if g := bl.byModel[r.model]; g != nil && len(g.ttft) >= uploadMinBaseline {
		return g.settle()
	}
	return nil
}

// uploadEstimate is what the large requests of a period say.
type uploadEstimate struct {
	secs, cons []float64 // seconds per megabyte, plain and allowing for context
	slots      map[int64]bool
	longCtx    int
	ratios     []float64 // time to first token over the baseline
	genRatios  []float64
	extra      int64
	perBucket  [][]float64
	sessions   map[string]*uploadWait
}

// uploadWait is the extra wait of one session's requests.
type uploadWait struct {
	extra     int64
	maxExcess int64
	turn      string
}

func estimateUpload(rows []uploadRow, bl *baselines, bucket func(int64) int, n int) uploadEstimate {
	e := uploadEstimate{slots: map[int64]bool{}, perBucket: make([][]float64, n), sessions: map[string]*uploadWait{}}
	for i := range rows {
		r := &rows[i]
		if !r.hit || !r.hasTTFT || !r.hasBody || r.body < uploadWaitBytes {
			continue
		}
		b := -1
		if bucket != nil {
			b = bucket(r.ts)
		}
		g := bl.of(r, b)
		if g == nil {
			continue
		}
		excess := r.ttft - g.ttftMed
		if excess > 0 {
			e.extra += excess
			w := e.sessions[r.session]
			if w == nil {
				w = &uploadWait{}
				e.sessions[r.session] = w
			}
			w.extra += excess
			if excess > w.maxExcess {
				w.maxExcess, w.turn = excess, r.turn
			}
		}
		if r.body < uploadBigBytes {
			continue
		}
		mb := float64(r.body) / 1e6
		sec := float64(excess) / 1000 / mb
		allow := uploadCtxMSPer100k * float64(max(0, r.ctx-g.ctxMed)) / 1e5
		e.secs = append(e.secs, sec)
		e.cons = append(e.cons, (float64(excess)-allow)/1000/mb)
		e.slots[r.ts/uploadSlotMS] = true
		if float64(r.ctx) > uploadLongContext*float64(g.maxCtx) {
			e.longCtx++
		}
		if g.ttftMed > 0 {
			e.ratios = append(e.ratios, float64(r.ttft)/float64(g.ttftMed))
		}
		if r.hasGen && g.genMed != nil && *g.genMed > 0 {
			e.genRatios = append(e.genRatios, r.gen / *g.genMed)
		}
		if b >= 0 {
			e.perBucket[b] = append(e.perBucket[b], sec)
		}
	}
	return e
}

// smallByKey returns the time to first token of the small requests by model
// and effort.
func smallByKey(rows []uploadRow) map[string][]int64 {
	m := map[string][]int64{}
	for i := range rows {
		if r := &rows[i]; r.small() {
			m[r.key] = append(m[r.key], r.ttft)
		}
	}
	return m
}

// dominant picks the model and effort with the most small requests in cur
// among those with enough in both cur and ref, and returns its medians; an
// empty key and nils when there is none.
func dominant(cur, ref map[string][]int64) (string, *int64, *int64) {
	best := ""
	for k, xs := range cur {
		if len(xs) < uploadMinBaseline || len(ref[k]) < uploadMinBaseline {
			continue
		}
		if best == "" || len(xs) > len(cur[best]) || (len(xs) == len(cur[best]) && k < best) {
			best = k
		}
	}
	if best == "" {
		return "", nil, nil
	}
	return best, median(slices.Clone(cur[best])), median(slices.Clone(ref[best]))
}

// uploadBins fills the request body bins from the requests of the period.
func uploadBins(rows []uploadRow, bins []UploadBin) {
	hit := make([][]int64, len(bins))
	miss := make([][]int64, len(bins))
	gen := make([][]float64, len(bins))
	for i := range rows {
		r := &rows[i]
		if !r.hasBody {
			continue
		}
		b := len(UploadBins) - 1
		for b > 0 && r.body < UploadBins[b] {
			b--
		}
		bins[b].Requests++
		if r.hasTTFT {
			if r.hit {
				hit[b] = append(hit[b], r.ttft)
			} else {
				miss[b] = append(miss[b], r.ttft)
			}
		}
		if r.hasGen {
			gen[b] = append(gen[b], r.gen)
		}
	}
	for b := range bins {
		bins[b].HitN, bins[b].HitTTFTMS = int64(len(hit[b])), median(hit[b])
		bins[b].MissN, bins[b].MissTTFTMS = int64(len(miss[b])), median(miss[b])
		bins[b].GenN, bins[b].GenTPS = int64(len(gen[b])), medianFloat(gen[b])
	}
}

// uploadSessions folds the waits into top-level sessions and returns the ones
// that waited longest, with their largest body, titles and projects.
func (s *Store) uploadSessions(ctx context.Context, rows []uploadRow, waits map[string]*uploadWait) ([]UploadSession, error) {
	out := []UploadSession{}
	if len(waits) == 0 {
		return out, nil
	}
	roots, err := s.roots(ctx)
	if err != nil {
		return nil, err
	}
	type acc struct {
		UploadSession
		best int64
	}
	byTop := map[string]*acc{}
	for sid, w := range waits {
		top := roots(sid)
		a := byTop[top]
		if a == nil {
			a = &acc{UploadSession: UploadSession{SessionID: top}}
			byTop[top] = a
		}
		a.ExtraWaitMS += w.extra
		if w.maxExcess > a.best {
			a.best, a.TurnID = w.maxExcess, ""
			if sid == top {
				a.TurnID = w.turn
			}
		}
	}
	for i := range rows {
		r := &rows[i]
		if !r.hasBody {
			continue
		}
		a := byTop[roots(r.session)]
		if a == nil {
			continue
		}
		if r.body >= uploadBigBytes {
			a.Big++
		}
		if r.body > a.MaxBody {
			a.MaxBody = r.body
			a.ImageShare = float64(r.image) / float64(r.body)
		}
	}
	for _, a := range byTop {
		out = append(out, a.UploadSession)
	}
	slices.SortFunc(out, func(a, b UploadSession) int {
		return cmp.Or(cmp.Compare(b.ExtraWaitMS, a.ExtraWaitMS), cmp.Compare(a.SessionID, b.SessionID))
	})
	out = out[:min(len(out), uploadMaxSessions)]
	ids := make([]string, len(out))
	idx := map[string]int{}
	for i, t := range out {
		ids[i] = t.SessionID
		idx[t.SessionID] = i
	}
	err = s.each(ctx, `SELECT s.id, COALESCE(s.title, ''), COALESCE(p.name, '')
		FROM sessions s LEFT JOIN projects p ON p.id = s.project_id WHERE s.id IN (`+placeholders(len(ids))+`)`,
		anys(ids), func(scan func(...any) error) error {
			var id, title, project string
			if err := scan(&id, &title, &project); err != nil {
				return err
			}
			out[idx[id]].Title, out[idx[id]].Project = title, project
			return nil
		})
	return out, err
}

// quantile is the p-quantile of sorted xs, interpolating between ranks.
func quantile(xs []float64, p float64) float64 {
	if len(xs) == 0 {
		return 0
	}
	pos := p * float64(len(xs)-1)
	lo := int(pos)
	if lo+1 >= len(xs) {
		return xs[len(xs)-1]
	}
	return xs[lo] + (xs[lo+1]-xs[lo])*(pos-float64(lo))
}
