//go:build test

package v1

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	db "tounilab.com/vessel/db/v1"
	cdt "tounilab.com/vessel/pkg/query/condition"
	"tounilab.com/vessel/pkg/query/options"
)

type batchDB struct {
	db.DB // nil: a method no test expects panics

	mu sync.Mutex

	insertCalls  int
	insertsCalls int
	upsertCalls  int
	upsertsCalls int
	execCalls    int

	insertTables  []string
	insertsTables []string
	upsertTables  []string
	upsertsTables []string
	insertRows    []map[string]any
	insertsRows   [][]map[string]any
	upsertRows    []map[string]any
	upsertsRows   [][]map[string]any
	upsertOpts    []*options.UpsertOptions
	upsertsOpts   []*options.UpsertOptions

	insertsErr          error
	insertsRowsAffected int64
}

func (b *batchDB) Insert(
	_ context.Context,
	table string,
	data map[string]any,
	_ *options.QueryOptions,
) (*db.ExecResult, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	b.insertCalls++
	b.insertTables = append(b.insertTables, table)
	b.insertRows = append(b.insertRows, data)
	return &db.ExecResult{RowsAffected: 1}, nil
}

func (b *batchDB) Inserts(
	_ context.Context,
	table string,
	data []map[string]any,
	_ *options.QueryOptions,
) (*db.ExecResult, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	b.insertsCalls++
	b.insertsTables = append(b.insertsTables, table)
	b.insertsRows = append(b.insertsRows, append([]map[string]any(nil), data...))
	if b.insertsErr != nil {
		return nil, b.insertsErr
	}
	rowsAffected := b.insertsRowsAffected
	if rowsAffected == 0 {
		rowsAffected = int64(len(data))
	}
	return &db.ExecResult{RowsAffected: rowsAffected}, nil
}

func (b *batchDB) Exec(_ context.Context, _ string, _ ...any) (*db.ExecResult, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	b.execCalls++
	return &db.ExecResult{RowsAffected: 1}, nil
}

func (b *batchDB) calls() (insertCalls int, insertsCalls int, execCalls int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.insertCalls, b.insertsCalls, b.execCalls
}

func (b *batchDB) upsertRecords() (
	upsertCalls int,
	tables []string,
	rows []map[string]any,
	upsertOpts []*options.UpsertOptions,
) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.upsertCalls,
		append([]string(nil), b.upsertTables...),
		append([]map[string]any(nil), b.upsertRows...),
		append([]*options.UpsertOptions(nil), b.upsertOpts...)
}

func (b *batchDB) bulkUpsertRecords() (
	upsertsCalls int,
	tables []string,
	rows [][]map[string]any,
	upsertOpts []*options.UpsertOptions,
) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.upsertsCalls,
		append([]string(nil), b.upsertsTables...),
		append([][]map[string]any(nil), b.upsertsRows...),
		append([]*options.UpsertOptions(nil), b.upsertsOpts...)
}

func (b *batchDB) Get(
	context.Context,
	string,
	[]cdt.Expression,
	[]cdt.Join,
	cdt.Condition,
	*options.QueryOptions,
) ([]map[string]any, error) {
	return nil, nil
}

func (b *batchDB) GetRaw(
	context.Context,
	string,
	[]cdt.Expression,
	[]cdt.Join,
	cdt.Condition,
	*options.QueryOptions,
) (*db.RowsAdapter, error) {
	return nil, nil
}

func (b *batchDB) GetByID(
	context.Context,
	string,
	any,
	[]cdt.Join,
	*options.QueryOptions,
) ([]map[string]any, error) {
	return nil, nil
}

func (b *batchDB) GetByIDRaw(
	context.Context,
	string,
	any,
	[]cdt.Join,
	*options.QueryOptions,
) (*db.RowsAdapter, error) {
	return nil, nil
}

func (b *batchDB) Query(context.Context, string, ...any) ([]map[string]any, error) {
	return nil, nil
}

func (b *batchDB) QueryRaw(context.Context, string, ...any) (*db.RowsAdapter, error) {
	return nil, nil
}

func (b *batchDB) GetQuery(
	string,
	[]cdt.Expression,
	[]cdt.Join,
	cdt.Condition,
	*options.QueryOptions,
) (string, []any, error) {
	return "", nil, nil
}

func (b *batchDB) GetByIDQuery(string, any, []cdt.Join, *options.QueryOptions) (string, []any, error) {
	return "", nil, nil
}

func (b *batchDB) InsertQuery(string, map[string]any, *options.QueryOptions) (string, []any, error) {
	return "", nil, nil
}

func (b *batchDB) InsertsQuery(string, []map[string]any, *options.QueryOptions) (string, []any, error) {
	return "", nil, nil
}

func (b *batchDB) Upsert(
	_ context.Context,
	table string,
	data map[string]any,
	upsertOpts *options.UpsertOptions,
	_ *options.QueryOptions,
) (*db.ExecResult, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	b.upsertCalls++
	b.upsertTables = append(b.upsertTables, table)
	b.upsertRows = append(b.upsertRows, data)
	b.upsertOpts = append(b.upsertOpts, upsertOpts)
	return &db.ExecResult{RowsAffected: 1}, nil
}

func (b *batchDB) Upserts(
	_ context.Context,
	table string,
	data []map[string]any,
	upsertOpts *options.UpsertOptions,
	_ *options.QueryOptions,
) (*db.ExecResult, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	b.upsertsCalls++
	b.upsertsTables = append(b.upsertsTables, table)
	b.upsertsRows = append(b.upsertsRows, append([]map[string]any(nil), data...))
	b.upsertsOpts = append(b.upsertsOpts, upsertOpts)
	return &db.ExecResult{RowsAffected: int64(len(data))}, nil
}

func (b *batchDB) UpsertQuery(
	string,
	map[string]any,
	*options.UpsertOptions,
	*options.QueryOptions,
) (string, []any, error) {
	return "", nil, nil
}

func (b *batchDB) UpsertsQuery(
	string,
	[]map[string]any,
	*options.UpsertOptions,
	*options.QueryOptions,
) (string, []any, error) {
	return "", nil, nil
}

func (b *batchDB) Update(
	context.Context,
	string,
	map[string]any,
	[]cdt.Join,
	cdt.Condition,
	*options.QueryOptions,
) (*db.ExecResult, error) {
	return &db.ExecResult{RowsAffected: 1}, nil
}

func (b *batchDB) UpdateQuery(
	string,
	map[string]any,
	[]cdt.Join,
	cdt.Condition,
	*options.QueryOptions,
) (string, []any, error) {
	return "", nil, nil
}

func (b *batchDB) Delete(
	context.Context,
	string,
	[]cdt.Join,
	cdt.Condition,
	*options.QueryOptions,
) (*db.ExecResult, error) {
	return &db.ExecResult{RowsAffected: 1}, nil
}

func (b *batchDB) DeleteQuery(string, []cdt.Join, cdt.Condition, *options.QueryOptions) (string, []any, error) {
	return "", nil, nil
}

func (b *batchDB) Explain(context.Context, string, ...any) (*db.RowsAdapter, error) {
	return nil, nil
}

func (b *batchDB) Begin(context.Context, ...db.TransactionOptions) (db.Tx, error) {
	return nil, nil
}

func (b *batchDB) WithTransaction(context.Context, func(db.Tx) error, ...db.TransactionOptions) error {
	return nil
}

func (b *batchDB) Ping(context.Context) error {
	return nil
}

func (b *batchDB) PoolStats() (*db.PoolStatistics, error) {
	return &db.PoolStatistics{}, nil
}

func (b *batchDB) Close() error {
	return nil
}

func TestWriteWorkerBatchingDisabledUsesSingleInsert(t *testing.T) {
	fake := &batchDB{}
	de, worker, cancel := newBatchTestEntry(fake, false, 10, time.Hour)
	defer cancel()

	de.wg.Add(1)
	go de.writeWorker(de.ctx, worker)

	q := insertQuery("users", map[string]any{"email": "a@example.com", "name": "A"})
	worker.queue <- q
	resp := readBatchResponse(t, q)
	cancel()
	de.wg.Wait()

	require.NoError(t, resp.Error)
	assert.Equal(t, int64(1), resp.ExecData.RowsAffected)
	insertCalls, insertsCalls, _ := fake.calls()
	assert.Equal(t, 1, insertCalls)
	assert.Equal(t, 0, insertsCalls)
}

func TestWriteWorkerProcessesUpsert(t *testing.T) {
	fake := &batchDB{}
	de, worker, cancel := newBatchTestEntry(fake, false, 10, time.Hour)
	defer cancel()

	de.wg.Add(1)
	go de.writeWorker(de.ctx, worker)

	upsertOpts := &options.UpsertOptions{
		ConflictColumns: []string{"email"},
		Action:          options.UpsertDoUpdate,
		UpdateColumns:   []string{"name"},
	}
	q := upsertQuery("users", map[string]any{"email": "a@example.com", "name": "A"}, upsertOpts)
	worker.queue <- q
	resp := readBatchResponse(t, q)
	cancel()
	de.wg.Wait()

	require.NoError(t, resp.Error)
	assert.Equal(t, int64(1), resp.ExecData.RowsAffected)
	upsertCalls, tables, rows, opts := fake.upsertRecords()
	assert.Equal(t, 1, upsertCalls)
	assert.Equal(t, []string{"users"}, tables)
	assert.Equal(t, "a@example.com", rows[0]["email"])
	assert.Same(t, upsertOpts, opts[0])
}

func TestWriteWorkerProcessesUpserts(t *testing.T) {
	fake := &batchDB{}
	de, worker, cancel := newBatchTestEntry(fake, false, 10, time.Hour)
	defer cancel()

	de.wg.Add(1)
	go de.writeWorker(de.ctx, worker)

	upsertOpts := &options.UpsertOptions{
		ConflictColumns: []string{"email"},
		Action:          options.UpsertDoUpdate,
		UpdateColumns:   []string{"name"},
	}
	q := upsertsQuery(
		"users",
		[]map[string]any{
			{"email": "a@example.com", "name": "A"},
			{"email": "b@example.com", "name": "B"},
		},
		upsertOpts,
	)
	worker.queue <- q
	resp := readBatchResponse(t, q)
	cancel()
	de.wg.Wait()

	require.NoError(t, resp.Error)
	assert.Equal(t, int64(2), resp.ExecData.RowsAffected)
	upsertsCalls, tables, rows, opts := fake.bulkUpsertRecords()
	assert.Equal(t, 1, upsertsCalls)
	assert.Equal(t, []string{"users"}, tables)
	assert.Len(t, rows[0], 2)
	assert.Equal(t, "a@example.com", rows[0][0]["email"])
	assert.Same(t, upsertOpts, opts[0])
}

func TestWriteBatchingWorkerFlushesCompatibleInsertsAtMaxRows(t *testing.T) {
	fake := &batchDB{}
	de, worker, cancel := newBatchTestEntry(fake, true, 2, time.Hour)
	defer cancel()
	go de.writeBatchingWorker(de.ctx, worker)

	q1 := insertQuery("users", map[string]any{"email": "a@example.com", "name": "A"})
	q2 := insertQuery("users", map[string]any{"email": "b@example.com", "name": "B"})
	worker.queue <- q1
	worker.queue <- q2

	require.NoError(t, readBatchResponse(t, q1).Error)
	require.NoError(t, readBatchResponse(t, q2).Error)
	insertCalls, insertsCalls, _ := fake.calls()
	assert.Equal(t, 0, insertCalls)
	assert.Equal(t, 1, insertsCalls)
	assert.Len(t, fake.insertsRows[0], 2)
}

// Rows that together have more parameters than one statement allows go in as
// few statements as hold them.
func TestWriteBatchingWorkerFlushesBeforeTooManyParameters(t *testing.T) {
	fake := &batchDB{}
	de, worker, cancel := newBatchTestEntry(fake, true, 10, time.Hour)
	defer cancel()
	row := map[string]any{}
	for i := range 65535 / 2 {
		row["c"+strconv.Itoa(i)] = i
	}
	queries := make([]*Query, 5)
	for i := range queries {
		queries[i] = insertQuery("wide", row)
		worker.queue <- queries[i]
	}
	worker.queue <- &Query{ // sends what is left
		Request:    ReqExec,
		Data:       &QueryData{Query: "SELECT 1"},
		ResponseCh: make(chan *QueryResponse, 1),
	}
	go de.writeBatchingWorker(de.ctx, worker)
	for _, q := range queries {
		require.NoError(t, readBatchResponse(t, q).Error)
	}
	_, insertsCalls, _ := fake.calls()
	assert.Equal(t, 3, insertsCalls)
}

func TestWriteBatchingWorkerPreservesRawExprValues(t *testing.T) {
	fake := &batchDB{}
	de, worker, cancel := newBatchTestEntry(fake, true, 2, time.Hour)
	defer cancel()
	go de.writeBatchingWorker(de.ctx, worker)

	now := cdt.RawExpr("NOW()")
	q1 := insertQuery("jobs", map[string]any{"id": 1, "created_at": now})
	q2 := insertQuery("jobs", map[string]any{"id": 2, "created_at": now})
	worker.queue <- q1
	worker.queue <- q2

	require.NoError(t, readBatchResponse(t, q1).Error)
	require.NoError(t, readBatchResponse(t, q2).Error)
	_, insertsCalls, _ := fake.calls()
	require.Equal(t, 1, insertsCalls)
	require.Len(t, fake.insertsRows[0], 2)
	for _, row := range fake.insertsRows[0] {
		assert.Equal(t, now, row["created_at"], "batched rows must keep RawExpr values for inline rendering")
	}
}

func TestWriteBatchingWorkerFlushesOnDelay(t *testing.T) {
	fake := &batchDB{}
	de, worker, cancel := newBatchTestEntry(fake, true, 10, time.Millisecond)
	defer cancel()
	go de.writeBatchingWorker(de.ctx, worker)

	q := insertQuery("users", map[string]any{"email": "a@example.com", "name": "A"})
	worker.queue <- q

	require.NoError(t, readBatchResponse(t, q).Error)
	_, insertsCalls, _ := fake.calls()
	assert.Equal(t, 1, insertsCalls)
}

func TestWriteBatchingWorkerFlushesOnIncompatibleTable(t *testing.T) {
	fake := &batchDB{}
	de, worker, cancel := newBatchTestEntry(fake, true, 10, time.Hour)
	defer cancel()
	go de.writeBatchingWorker(de.ctx, worker)

	q1 := insertQuery("users", map[string]any{"email": "a@example.com", "name": "A"})
	q2 := insertQuery("accounts", map[string]any{"email": "b@example.com", "name": "B"})
	worker.queue <- q1
	worker.queue <- q2

	require.NoError(t, readBatchResponse(t, q1).Error)
	cancel()
	require.NoError(t, readBatchResponse(t, q2).Error)
	_, insertsCalls, _ := fake.calls()
	assert.Equal(t, 2, insertsCalls)
}

func TestWriteBatchingWorkerDoesNotBatchDifferentColumns(t *testing.T) {
	fake := &batchDB{}
	de, worker, cancel := newBatchTestEntry(fake, true, 10, time.Hour)
	defer cancel()
	go de.writeBatchingWorker(de.ctx, worker)

	q1 := insertQuery("users", map[string]any{"email": "a@example.com", "name": "A"})
	q2 := insertQuery("users", map[string]any{"email": "b@example.com", "age": 42})
	worker.queue <- q1
	worker.queue <- q2

	require.NoError(t, readBatchResponse(t, q1).Error)
	cancel()
	require.NoError(t, readBatchResponse(t, q2).Error)
	_, insertsCalls, _ := fake.calls()
	assert.Equal(t, 2, insertsCalls)
}

func TestWriteBatchingWorkerFlushesBeforeDirectWrite(t *testing.T) {
	fake := &batchDB{}
	de, worker, cancel := newBatchTestEntry(fake, true, 10, time.Hour)
	defer cancel()
	go de.writeBatchingWorker(de.ctx, worker)

	insert := insertQuery("users", map[string]any{"email": "a@example.com", "name": "A"})
	exec := &Query{
		Request:    ReqExec,
		Data:       &QueryData{Query: "UPDATE users SET name = ?", Params: []any{"B"}},
		ResponseCh: make(chan *QueryResponse, 1),
	}
	worker.queue <- insert
	worker.queue <- exec

	require.NoError(t, readBatchResponse(t, insert).Error)
	require.NoError(t, readBatchResponse(t, exec).Error)
	_, insertsCalls, execCalls := fake.calls()
	assert.Equal(t, 1, insertsCalls)
	assert.Equal(t, 1, execCalls)
}

func TestWriteBatchingWorkerFlushesBeforeUpsert(t *testing.T) {
	fake := &batchDB{}
	de, worker, cancel := newBatchTestEntry(fake, true, 10, time.Hour)
	defer cancel()
	go de.writeBatchingWorker(de.ctx, worker)

	insert := insertQuery("users", map[string]any{"email": "a@example.com", "name": "A"})
	upsertOpts := &options.UpsertOptions{
		ConflictColumns: []string{"email"},
		Action:          options.UpsertDoUpdate,
		UpdateColumns:   []string{"name"},
	}
	upsert := upsertQuery(
		"users",
		map[string]any{"email": "a@example.com", "name": "B"},
		upsertOpts,
	)
	worker.queue <- insert
	worker.queue <- upsert

	require.NoError(t, readBatchResponse(t, insert).Error)
	require.NoError(t, readBatchResponse(t, upsert).Error)
	insertCalls, insertsCalls, execCalls := fake.calls()
	assert.Equal(t, 0, insertCalls)
	assert.Equal(t, 1, insertsCalls)
	assert.Equal(t, 0, execCalls)
	upsertCalls, _, _, opts := fake.upsertRecords()
	assert.Equal(t, 1, upsertCalls)
	assert.Same(t, upsertOpts, opts[0])
}

func TestWriteBatchingWorkerFlushesBeforeUpserts(t *testing.T) {
	fake := &batchDB{}
	de, worker, cancel := newBatchTestEntry(fake, true, 10, time.Hour)
	defer cancel()
	go de.writeBatchingWorker(de.ctx, worker)

	insert := insertQuery("users", map[string]any{"email": "a@example.com", "name": "A"})
	upsertOpts := &options.UpsertOptions{
		ConflictColumns: []string{"email"},
		Action:          options.UpsertDoUpdate,
		UpdateColumns:   []string{"name"},
	}
	upserts := upsertsQuery(
		"users",
		[]map[string]any{
			{"email": "a@example.com", "name": "B"},
			{"email": "b@example.com", "name": "C"},
		},
		upsertOpts,
	)
	worker.queue <- insert
	worker.queue <- upserts

	require.NoError(t, readBatchResponse(t, insert).Error)
	require.NoError(t, readBatchResponse(t, upserts).Error)
	insertCalls, insertsCalls, execCalls := fake.calls()
	assert.Equal(t, 0, insertCalls)
	assert.Equal(t, 1, insertsCalls)
	assert.Equal(t, 0, execCalls)
	upsertsCalls, _, rows, opts := fake.bulkUpsertRecords()
	assert.Equal(t, 1, upsertsCalls)
	assert.Len(t, rows[0], 2)
	assert.Same(t, upsertOpts, opts[0])
}

func TestWriteBatchingWorkerFansOutBatchError(t *testing.T) {
	batchErr := errors.New("batch failed")
	fake := &batchDB{insertsErr: batchErr}
	de, worker, cancel := newBatchTestEntry(fake, true, 2, time.Hour)
	defer cancel()
	go de.writeBatchingWorker(de.ctx, worker)

	q1 := insertQuery("users", map[string]any{"email": "a@example.com", "name": "A"})
	q2 := insertQuery("users", map[string]any{"email": "b@example.com", "name": "B"})
	worker.queue <- q1
	worker.queue <- q2

	assert.ErrorIs(t, readBatchResponse(t, q1).Error, batchErr)
	assert.ErrorIs(t, readBatchResponse(t, q2).Error, batchErr)
	_, insertsCalls, _ := fake.calls()
	assert.Equal(t, 1, insertsCalls, "a statement that may have run is not sent again")
}

func TestWriteBatchingWorkerFlushesOnStop(t *testing.T) {
	fake := &batchDB{}
	de, worker, cancel := newBatchTestEntry(fake, true, 10, time.Hour)
	worker.queue = make(chan *Query)
	go de.writeBatchingWorker(de.ctx, worker)

	q := insertQuery("users", map[string]any{"email": "a@example.com", "name": "A"})
	sent := make(chan struct{})
	go func() {
		worker.queue <- q
		close(sent)
	}()
	<-sent
	cancel()

	require.NoError(t, readBatchResponse(t, q).Error)
	_, insertsCalls, _ := fake.calls()
	assert.Equal(t, 1, insertsCalls)
}

func TestWriteBatchingWorkerConcurrentInsertProducers(t *testing.T) {
	fake := &batchDB{}
	de, worker, cancel := newBatchTestEntry(fake, true, 100, 2*time.Millisecond)
	defer cancel()
	go de.writeBatchingWorker(de.ctx, worker)

	const total = 50
	queries := make([]*Query, total)
	var wg sync.WaitGroup
	for i := range total {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			q := insertQuery("users", map[string]any{"email": idx, "name": "user"})
			queries[idx] = q
			worker.queue <- q
		}(i)
	}
	wg.Wait()

	for _, q := range queries {
		require.NoError(t, readBatchResponse(t, q).Error)
	}
	_, insertsCalls, _ := fake.calls()
	assert.GreaterOrEqual(t, insertsCalls, 1)
}

func TestWriteBatchingRoutesCompatibleInsertsToSameWorker(t *testing.T) {
	counter, err := NewAtomicWrapCounter(8)
	require.NoError(t, err)
	de := &DBEntry{
		writeBatchingEnabled: true,
		writeWorkerIdx:       counter,
		writeQueue:           make([]*dbEntryWorker, 8),
	}
	for i := range de.writeQueue {
		de.writeQueue[i] = &dbEntryWorker{queue: make(chan *Query, 1)}
	}

	first := de.nextWriteWorkerIndex(insertQuery("users", map[string]any{"id": 1, "name": "Ada"}))
	second := de.nextWriteWorkerIndex(insertQuery("users", map[string]any{"name": "Linus", "id": 2}))

	assert.Equal(t, first, second)
}

func TestWriteBatchingDisabledUsesRoundRobinRouting(t *testing.T) {
	counter, err := NewAtomicWrapCounter(8)
	require.NoError(t, err)
	de := &DBEntry{
		writeBatchingEnabled: false,
		writeWorkerIdx:       counter,
		writeQueue:           make([]*dbEntryWorker, 8),
	}

	assert.Equal(t, int64(1), de.nextWriteWorkerIndex(insertQuery("users", map[string]any{"id": 1})))
	assert.Equal(t, int64(2), de.nextWriteWorkerIndex(insertQuery("users", map[string]any{"id": 2})))
}

func newBatchTestEntry(
	fake *batchDB,
	enabled bool,
	maxRows int,
	maxDelay time.Duration,
) (*DBEntry, *dbEntryWorker, context.CancelFunc) {
	ctx, cancel := context.WithCancel(context.Background())
	worker := &dbEntryWorker{queue: make(chan *Query, 100)}
	de := &DBEntry{
		ctx:                  ctx,
		cancel:               cancel,
		name:                 "test",
		db:                   fake,
		logger:               &noOpLogger{},
		writeBatchingEnabled: enabled,
		writeBatchMaxRows:    maxRows,
		writeBatchMaxDelay:   maxDelay,
	}
	return de, worker, cancel
}

func insertQuery(table string, data map[string]any) *Query {
	return &Query{
		Request: ReqInsert,
		Data: &QueryData{
			Table: table,
			Data:  data,
		},
		ResponseCh: make(chan *QueryResponse, 1),
	}
}

func upsertQuery(table string, data map[string]any, upsertOpts *options.UpsertOptions) *Query {
	return &Query{
		Request: ReqUpsert,
		Data: &QueryData{
			Table:      table,
			Data:       data,
			UpsertOpts: upsertOpts,
		},
		ResponseCh: make(chan *QueryResponse, 1),
	}
}

func upsertsQuery(table string, data []map[string]any, upsertOpts *options.UpsertOptions) *Query {
	return &Query{
		Request: ReqUpserts,
		Data: &QueryData{
			Table:      table,
			BulkData:   data,
			UpsertOpts: upsertOpts,
		},
		ResponseCh: make(chan *QueryResponse, 1),
	}
}

func readBatchResponse(t *testing.T, q *Query) *QueryResponse {
	t.Helper()
	select {
	case resp := <-q.ResponseCh:
		return resp
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for batch response")
		return nil
	}
}
