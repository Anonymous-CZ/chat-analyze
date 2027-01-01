package app

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/chenz/chat-analyze/internal/archive"
	"github.com/chenz/chat-analyze/internal/source"
)

var errPause = errors.New("已在安全边界暂停")

func pending(status string) bool {
	return status == "paused" || status == "interrupted" || status == "failed"
}

func targetDir(dest, key string) (string, error) {
	src, acc, ok := splitKey(key)
	name := archive.AccountDir(acc)
	if !ok || (src != "wechat" && src != "dingtalk") || name == "" || !filepath.IsLocal(name) {
		return "", errors.New("无法定位导出账号")
	}
	return filepath.Join(dest, src, name), nil
}

func (s *Service) jobPath() string { return filepath.Join(s.cfg.DataRoot, ".export-task.json") }

func (s *Service) releaseLocked() {
	for _, f := range s.job.locks {
		_ = f.Close()
	}
	s.job.locks = nil
}

func (s *Service) claimLocked(dest string) error {
	for _, root := range []string{s.cfg.DataRoot, dest} {
		if len(s.job.locks) > 0 && SamePath(root, s.cfg.DataRoot) {
			continue
		}
		f, err := os.OpenFile(filepath.Join(root, ".export.lock"), os.O_RDWR|os.O_CREATE, 0600)
		if err != nil {
			s.releaseLocked()
			return err
		}
		s.job.locks = append(s.job.locks, f)
		if err = lockExportFile(f); err != nil {
			s.releaseLocked()
			return fmt.Errorf("目录被其他导出进程占用: %w", err)
		}
	}
	// 同一目录的另一进程可能已经完成了一轮。
	disk, err := s.readJob()
	if err != nil || disk.JobID != s.job.snap.JobID || disk.Revision != s.job.snap.Revision {
		s.releaseLocked()
		if err != nil {
			return err
		}
		return errors.New("其他进程已更新任务，请重新打开服务")
	}
	return nil
}

// 每次写入同时替换状态和已提交账号清单。会话游标由 archive 在同卷独立同步。
func (s *Service) saveLocked() error {
	snap := s.job.snap
	snap.Revision++
	snap.NextID = s.job.nextID
	snap.BatchActive = false
	snap.Message = "" // 不记录即时会话标题或日志
	b, err := json.Marshal(snap)
	if err == nil {
		err = archive.AtomicFile(s.jobPath(), b, 0600)
	}
	if err != nil {
		return fmt.Errorf("保存导出断点失败: %w", err)
	}
	s.job.snap.Revision = snap.Revision
	return nil
}

func (s *Service) readJob() (ExportSnapshot, error) {
	var snap ExportSnapshot
	b, err := os.ReadFile(s.jobPath())
	if os.IsNotExist(err) {
		return snap, nil
	}
	if err != nil {
		return snap, err
	}
	if err = json.Unmarshal(b, &snap); err != nil {
		return snap, err
	}
	if _, err = hex.DecodeString(snap.JobID); err != nil || len(snap.JobID) != 32 || snap.Request == nil || !filepath.IsAbs(snap.Dest) || len(snap.Request.Accounts) != snap.Total || snap.Total == 0 {
		return snap, errors.New("任务文件损坏，不能安全恢复")
	}
	if snap.Request.Speed == "" {
		snap.Request.Speed = "safe"
	}
	if !validSpeed(snap.Request.Speed) {
		return snap, errors.New("断点中的资源档位无效")
	}
	if err := validateTargets(*snap.Request); err != nil {
		return snap, err
	}
	if snap.Done != len(snap.Completed) {
		return snap, errors.New("已完成账号清单异常")
	}
	matched := 0
	for _, key := range snap.Request.Accounts {
		if snap.Completed[key] {
			matched++
		}
	}
	if matched != snap.Done {
		return snap, errors.New("已完成账号不在原清单中")
	}
	return snap, nil
}

// 启动时只修复被中断的目录交换，绝不主动探测账号或重新运行导出。
func (s *Service) restoreJob() error {
	snap, err := s.readJob()
	if err != nil {
		return err
	}
	if snap.JobID == "" {
		return nil
	}
	s.job.snap = snap
	s.job.nextID = snap.NextID
	if !snap.Running && !pending(snap.Status) {
		return nil
	}
	s.job.snap.Running = false
	if snap.Running {
		s.job.snap.Status = "interrupted"
	}
	if err = s.claimLocked(snap.Dest); err != nil {
		s.job.snap.Problems = append(snap.Problems, err.Error())
		return nil
	}
	defer s.releaseLocked()
	if err := s.reconcileLocked(); err != nil {
		s.job.snap.Problems = append(s.job.snap.Problems, err.Error())
	}
	return nil
}

func (s *Service) reconcileLocked() error {
	j := &s.job.snap
	for _, key := range j.Request.Accounts {
		dir, err := targetDir(j.Dest, key)
		if err != nil {
			return err
		}
		published, err := archive.RecoverAccount(dir, j.JobID)
		if err != nil {
			return err
		}
		if !published && j.Completed[key] {
			return fmt.Errorf("已提交的账号 %s 归档缺失或已被替换，请核对目录后重试", key)
		}
		if !published && j.Current == key {
			n, offset, err := archive.SavedProgress(dir, j.JobID)
			if err != nil {
				return err
			}
			j.SavedSessions, j.SavedMessages = n, offset
		}
		if published && !j.Completed[key] {
			j.Indexed = false
			j.StickersDone = false
			if j.Current == key {
				j.Current = ""
				j.SavedSessions = 0
				j.SavedMessages = 0
			}
			if j.Completed == nil {
				j.Completed = map[string]bool{}
			}
			j.Completed[key] = true
			j.Done++
		}
	}
	return nil
}

func (s *Service) PauseExport(id string) error {
	s.job.mu.Lock()
	defer s.job.mu.Unlock()
	j := &s.job.snap
	if id == "" || j.JobID != id || !s.job.running || (j.Status != "running" && j.Status != "resuming" && j.Status != "finalizing") {
		return errors.New("当前任务不能暂停，请刷新状态")
	}
	j.Status = "pausing"
	return nil
}

func (s *Service) boundary(completed, total, offset int) error {
	s.job.mu.Lock()
	defer s.job.mu.Unlock()
	j := &s.job.snap
	if total >= 0 {
		j.SavedSessions = completed
		j.SavedMessages = offset
		j.Steps = total
	}
	switch j.Status {
	case "pausing":
		return errPause
	case "cancelling":
		return context.Canceled
	case "resuming":
		j.Status = "running"
	}
	return nil
}

func (s *Service) ResumeExport(id string, revision int) error {
	return s.resumeExport(id, revision, source.All())
}

func (s *Service) resumeExport(id string, revision int, sources []source.Source) error {
	s.activityMu.Lock()
	defer s.activityMu.Unlock()
	s.tjob.mu.Lock()
	busy := s.tjob.running || s.activeImages > 0
	s.tjob.mu.Unlock()
	if busy {
		return errors.New("补转码正在运行")
	}
	s.job.mu.Lock()
	defer s.job.mu.Unlock()
	j := &s.job.snap
	if s.job.running || j.JobID != id || !pending(j.Status) || revision != j.Revision {
		return errors.New("断点已变化，请刷新后再继续")
	}
	if err := s.claimLocked(j.Dest); err != nil {
		return err
	}
	if err := s.reconcileLocked(); err != nil {
		s.releaseLocked()
		return err
	}
	prev := *j
	j.Running = true
	j.Status = "resuming"
	j.Failed = 0
	j.EndedAt = time.Time{}
	j.Problems = nil
	j.Phase = "start"
	j.Message = "正在重新连接数据源"
	if err := s.launchLocked(sources); err != nil {
		*j = prev
		s.releaseLocked()
		return err
	}
	return nil
}

func (s *Service) launchLocked(sources []source.Source) error {
	if err := s.saveLocked(); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.job.cancel = cancel
	s.job.running = true
	s.job.finished = make(chan struct{})
	snap := s.job.snap
	go func() {
		defer cancel()
		s.runExport(ctx, *snap.Request, snap.Dest, snap.Partial, sources)
	}()
	return nil
}

func (s *Service) discardLocked() error {
	j := s.job.snap
	for _, key := range j.Request.Accounts {
		dir, err := targetDir(j.Dest, key)
		if err != nil {
			return err
		}
		if err := archive.DiscardCheckpoint(dir, j.JobID); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) CancelExport(id string) bool {
	s.job.mu.Lock()
	defer s.job.mu.Unlock()
	j := &s.job.snap
	if id == "" || id != j.JobID {
		return false
	}
	if !s.job.running {
		if !pending(j.Status) || s.claimLocked(j.Dest) != nil {
			return false
		}
		defer s.releaseLocked()
		if j.Done > 0 && !j.Indexed && SamePath(j.Dest, s.cfg.DataRoot) {
			if _, err := s.Sync(context.Background()); err != nil {
				j.Problems = append(j.Problems, err.Error())
				return false
			}
			j.Indexed = true
		}
		if err := s.discardLocked(); err != nil {
			j.Problems = append(j.Problems, err.Error())
			return false
		}
		j.Status = "cancelled"
		j.EndedAt = time.Now()
		if err := s.saveLocked(); err != nil {
			j.Status = "interrupted"
			j.Problems = append(j.Problems, err.Error())
			return false
		}
		return true
	}
	if j.Status == "cancelling" {
		return false
	}
	j.Status = "cancelling"
	s.job.cancel()
	return true
}

func (s *Service) closeExport() {
	s.job.mu.Lock()
	done := s.job.finished
	if s.job.running && s.job.snap.Status != "cancelling" {
		s.job.snap.Status = "pausing"
		s.job.cancel()
	}
	s.job.mu.Unlock()
	if done != nil {
		<-done
	}
}

func validateTargets(req ExportRequest) error {
	seen := map[string]bool{}
	for _, key := range req.Accounts {
		dir, err := targetDir("", key)
		if err != nil {
			return err
		}
		name := strings.ToLower(dir)
		if seen[name] {
			return errors.New("导出账号的目标目录重复")
		}
		seen[name] = true
	}
	return nil
}
