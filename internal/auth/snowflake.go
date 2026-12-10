package auth

import (
	"context"
	"errors"
	"sync"
	"time"
)

// snowflake 沿用旧生成器的 2026-01-01 UTC 纪元和 41/5/5/12 位布局。
type snowflake struct {
	mu             sync.Mutex
	node           int64
	last, sequence int64
}

const snowflakeEpoch int64 = 1767225600000

// next 在毫秒序列耗尽时等到下一毫秒。回拨时拒绝生成，不能用旧时间段重发 ID。
func (s *snowflake) next(ctx context.Context) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for {
		now := time.Now().UnixMilli() - snowflakeEpoch
		if now <= 0 || now >= 1<<41 || now < s.last {
			return 0, errors.New("当前时钟不能安全生成 Snowflake ID")
		}
		if now > s.last {
			s.last = now
			s.sequence = 0
			return now<<22 | s.node, nil
		}
		if s.sequence < 4095 {
			s.sequence++
			return now<<22 | s.node | s.sequence, nil
		}
		// 不自旋占用 CPU，也不能在请求已取消后继续等待。
		timer := time.NewTimer(time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return 0, ctx.Err()
		case <-timer.C:
		}
	}
}
