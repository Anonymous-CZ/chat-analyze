package app

import (
	"context"
	"errors"
)

func validSpeed(speed string) bool {
	return speed == "safe" || speed == "balanced" || speed == "max"
}

// SetExportSpeed 只替换不可变请求的副本。任务和断点版本仍由 saveLocked 维护，
// 档位另有版本号，避免账号正常提交使用户正在发送的调档请求失效。
func (s *Service) SetExportSpeed(id string, version int, speed string) error {
	if !validSpeed(speed) {
		return errors.New("未知的资源档位")
	}
	s.job.mu.Lock()
	defer s.job.mu.Unlock()
	j := &s.job.snap
	if id == "" || id != j.JobID || j.Request == nil || j.Done >= j.Total {
		return errors.New("任务已变化或没有待处理的账号")
	}
	if j.Status != "running" && j.Status != "resuming" && j.Status != "pausing" && !pending(j.Status) {
		return errors.New("当前阶段不能调整资源档位")
	}
	if !s.job.running {
		if err := s.claimLocked(j.Dest); err != nil {
			return err
		}
		defer s.releaseLocked()
	}
	if j.Request.Speed == speed {
		return nil
	}
	if j.SpeedRevision != version {
		return errors.New("档位已被其他窗口修改，请核对后重试")
	}
	old := j.Request
	next := *old
	next.Speed = speed
	j.Request = &next
	j.SpeedRevision++
	if err := s.saveLocked(); err != nil {
		j.Request = old
		j.SpeedRevision--
		return err
	}
	return nil
}

// 只在实际处理非空批次时确认生效。运行中的批次保持原并发，直至有序落盘结束。
func (s *Service) beginMediaBatch() (int, func(), error) {
	s.job.mu.Lock()
	defer s.job.mu.Unlock()
	j := &s.job.snap
	if j.Status == "pausing" {
		return 0, nil, errPause
	}
	if !s.job.running || j.Status == "cancelling" {
		return 0, nil, context.Canceled
	}
	if j.BatchActive {
		return 0, nil, errors.New("上一批媒体尚未完成")
	}
	j.AppliedSpeed = j.Request.Speed
	j.AppliedWorkers = SpeedWorkers(j.AppliedSpeed)
	j.BatchActive = true
	return j.AppliedWorkers, func() {
		s.job.mu.Lock()
		s.job.snap.BatchActive = false
		s.job.mu.Unlock()
	}, nil
}
