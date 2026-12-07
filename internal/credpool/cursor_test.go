package credpool

import (
	"errors"
	"testing"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/engine"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// failure 造一个带判定的凭据失败，等价于适配器从一次真实调用里读出的结论。
func failure(kind engine.CredentialFailureKind, status int, message string) *engine.CredentialError {
	return engine.SearchFailureWithKind("vendor", kind, status, message, nil)
}

func newCursor(t *testing.T, options Options, ids ...string) *Cursor {
	t.Helper()
	members := make([]Member, 0, len(ids))
	for _, id := range ids {
		members = append(members, Member{ID: id})
	}
	cursor, err := New("vendor", members, options)
	require.NoError(t, err)
	return cursor
}

// 顺序就是配置顺序：游标不做权重、不做排序。
func TestCursorOrderFollowsConfiguration(t *testing.T) {
	cursor := newCursor(t, Options{}, "a", "b", "c")
	assert.Equal(t, []string{"a", "b", "c"}, cursor.IDs())

	order := cursor.Order()
	require.Len(t, order, 3)
	assert.Equal(t, []string{"a", "b", "c"}, []string{order[0].ID, order[1].ID, order[2].ID})
}

// 被拒绝的那把进入冷却，下一次从最近可用的那把开始——不是把已知失效的 Key 再撞一遍。
func TestCursorSkipsRejectedCredentialAndPrefersTheWorkingOne(t *testing.T) {
	now := time.Now()
	cursor := newCursor(t, Options{Now: func() time.Time { return now }}, "bad", "good")

	cursor.MarkFailure("bad", failure(engine.FailureInvalidCredential, 401, "invalid key"))
	assert.False(t, cursor.Usable("bad"), "被拒绝的槽位要进入冷却")

	order := cursor.Order()
	require.Len(t, order, 1)
	assert.Equal(t, "good", order[0].ID)

	// 真正成功的那一刻才记首选；"还没试过"不等于"可用"。
	cursor.MarkSuccess("good")
	assert.Equal(t, "good", cursor.Memory().Preferred("vendor"))
}

// 冷却到期后要重新给机会，而不是永久拉黑。
func TestCursorCooldownExpires(t *testing.T) {
	now := time.Now()
	cursor := newCursor(t, Options{Now: func() time.Time { return now }}, "only")

	cursor.MarkFailure("only", failure(engine.FailureInvalidCredential, 401, "invalid key"))
	assert.False(t, cursor.Usable("only"))

	now = now.Add(DefaultInvalidCooldown + time.Second)
	assert.True(t, cursor.Usable("only"), "冷却到期后要重新给机会")
	assert.Len(t, cursor.Order(), 1)
}

// 权限（403）、上游故障与网络错误说明不了别的凭据行不行：调用方据此不换 Key，
// 游标也不该把这几个槽位记进冷却。
func TestCursorDoesNotCoolDownCredentialsOnNonCredentialFailures(t *testing.T) {
	for _, kind := range []engine.CredentialFailureKind{engine.FailureForbidden, engine.FailureUpstream, engine.FailureNetwork} {
		cursor := newCursor(t, Options{}, "a")
		cursor.MarkFailure("a", failure(kind, 0, "not a credential verdict"))
		assert.True(t, cursor.Usable("a"), "%s 不是这把凭据的过错，不该冷却它", kind)
	}
}

// 尝试预算是一次逻辑操作的总量：4 个候选、预算 2，就只能试 2 个。
func TestCursorAttemptBudgetBoundsRotation(t *testing.T) {
	cursor := newCursor(t, Options{MaxAttempts: 2}, "a", "b", "c", "d")
	assert.Equal(t, 2, cursor.AttemptBudget(4))
	assert.Equal(t, 2, cursor.AttemptBudget(2))
	assert.Equal(t, 1, cursor.AttemptBudget(1), "候选比预算少时按候选数")
}

// 同额度组共享一份消耗：组里一个被限流，整组跳过，别的组照常尝试。
func TestCursorQuotaGroupIsCooledDownAsOne(t *testing.T) {
	members := []Member{
		{ID: "shared-1", QuotaGroup: "org-a"},
		{ID: "shared-2", QuotaGroup: "org-a"},
		{ID: "independent", QuotaGroup: "org-b"},
	}
	cursor, err := New("vendor", members, Options{})
	require.NoError(t, err)

	cursor.MarkFailure("shared-1", failure(engine.FailureRateLimited, 429, "too many requests"))

	assert.False(t, cursor.Usable("shared-1"))
	assert.False(t, cursor.Usable("shared-2"), "同一份额度上的证据对整组成立")
	assert.True(t, cursor.Usable("independent"), "别的额度组不受影响")

	order := cursor.Order()
	require.Len(t, order, 1)
	assert.Equal(t, "independent", order[0].ID)
}

// Key 无效只说明这一把 Key：同组的兄弟还没被证明有问题，不该跟着一起跳过。
func TestCursorInvalidCredentialDoesNotCoolDownItsQuotaGroup(t *testing.T) {
	members := []Member{
		{ID: "shared-1", QuotaGroup: "org-a"},
		{ID: "shared-2", QuotaGroup: "org-a"},
	}
	cursor, err := New("vendor", members, Options{})
	require.NoError(t, err)

	cursor.MarkFailure("shared-1", failure(engine.FailureInvalidCredential, 401, "invalid key"))

	assert.False(t, cursor.Usable("shared-1"))
	assert.True(t, cursor.Usable("shared-2"))
}

// 全部冷却时游标不再给候选，并且错误能被识别成"没有可用凭据"而不是"查不到"。
func TestCursorReportsNoUsableCredentialWhenEverythingIsCooling(t *testing.T) {
	cursor := newCursor(t, Options{}, "only")
	cursor.MarkFailure("only", failure(engine.FailureQuotaExhausted, 402, "no balance"))

	assert.Empty(t, cursor.Order())
	assert.True(t, errors.Is(cursor.NoUsableCredential(), ErrNoUsableCredential))
}

// 全部尝试都失败时，错误要说明试了几个、池里共几个，并带上最后一次失败。
func TestCursorExhaustedNamesAttemptsAndLastFailure(t *testing.T) {
	cursor := newCursor(t, Options{}, "a", "b", "c", "d")
	last := failure(engine.FailureRateLimited, 429, "too many requests")

	err := cursor.Exhausted(2, FailureReason(last))
	assert.Contains(t, err.Error(), "2 of 4 credentials tried")
	assert.Contains(t, err.Error(), "rate_limited")
}

// 诊断要能回答"哪个槽位为什么没被用"，而不是只给一个"全部失败"。
func TestCursorStatesAndSnapshotsDescribeCooling(t *testing.T) {
	cursor := newCursor(t, Options{}, "a", "b")
	cursor.MarkFailure("a", failure(engine.FailureInvalidCredential, 401, "invalid key"))

	states := []State{cursor.State("a"), cursor.State("b")}
	assert.True(t, states[0].Blocked)
	assert.Equal(t, engine.FailureInvalidCredential, states[0].Kind)
	assert.Equal(t, "invalid key", states[0].Reason)
	assert.False(t, states[0].RetryAfter.IsZero())
	assert.False(t, states[1].Blocked)
	assert.Equal(t, State{}, cursor.State("unknown-id"), "不存在的槽位没有状态")

	snapshots := cursor.Memory().Snapshots("vendor", time.Now())
	require.Len(t, snapshots, 1)
	assert.Equal(t, "a", snapshots[0].MemberID)
	assert.True(t, snapshots[0].State.Blocked)
}

// 记忆是跨游标版本共享的：热更新换的是游标，不是"哪把 Key 坏了"这件事。
func TestCursorMemoryIsSharedAcrossVersions(t *testing.T) {
	now := time.Now()
	memory := NewMemory(MemoryOptions{})
	members := []Member{{ID: "a"}, {ID: "b"}}
	first, err := New("vendor", members, Options{Memory: memory, Now: func() time.Time { return now }})
	require.NoError(t, err)
	first.MarkFailure("a", failure(engine.FailureInvalidCredential, 401, "invalid key"))
	first.MarkSuccess("b")

	second, err := New("vendor", members, Options{Memory: memory, Now: func() time.Time { return now }})
	require.NoError(t, err)
	assert.Equal(t, "b", second.Memory().Preferred("vendor"))
	assert.False(t, second.Usable("a"))
	assert.Same(t, memory, second.Memory())
}

// 池子必须能被拆开又装回来：原子更新替换的是池对象，旧请求继续用自己那一版。
func TestCursorRejectsEmptyOrDuplicateSlots(t *testing.T) {
	if _, err := New("vendor", nil, Options{}); err == nil {
		t.Fatal("空池必须报错")
	}
	if _, err := New("", []Member{{ID: "a"}}, Options{}); err == nil {
		t.Fatal("缺少引擎名必须报错")
	}
	if _, err := New("vendor", []Member{{ID: "a"}, {ID: "a"}}, Options{}); err == nil {
		t.Fatal("重复的凭据 id 必须报错")
	}
	if _, err := New("vendor", []Member{{ID: "   "}}, Options{}); err == nil {
		t.Fatal("没有 id 的槽位必须报错")
	}
}
