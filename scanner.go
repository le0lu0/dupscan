package main

import (
	"context"
	"crypto/md5"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	exifremove "github.com/scottleedavis/go-exif-remove"
)

// 扫描状态常量
const (
	ScanStatusIdle    = "idle"
	ScanStatusRunning = "running"
	ScanStatusDone    = "done"
	ScanStatusError   = "error"
)

// ScanState 扫描状态数据
type ScanState struct {
	Status       string    `json:"status"`
	TotalFiles   int64     `json:"total_files"`
	ScannedSize  int64     `json:"scanned_size"` // 已扫描文件总大小
	Processed    int64     `json:"processed"`    // 已处理文件数（扫描+哈希计算）
	HashTotal    int64     `json:"hash_total"`   // 需计算哈希的总文件数
	CurrentStage string    `json:"current_stage"` // scanning, hashing, indexing
	CurrentPath  string    `json:"current_path"`
	Error        string    `json:"error,omitempty"`
	StartTime    time.Time `json:"-"`
	Duration     string    `json:"duration"`
	FolderID     int64     `json:"folder_id"` // 当前正在扫描的 Folder ID
}

// Scanner 扫描器核心
type Scanner struct {
	mu         sync.Mutex
	state      ScanState
	db         *sql.DB
	cancelFunc context.CancelFunc // 用于取消当前任务
}

// NewScanner 创建扫描器
func NewScanner(db *sql.DB) *Scanner {
	return &Scanner{
		db:    db,
		state: ScanState{Status: ScanStatusIdle},
	}
}

// GetState 获取当前状态副本
func (s *Scanner) GetState() ScanState {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.state
	if st.Status == ScanStatusRunning {
		st.Duration = time.Since(st.StartTime).Round(time.Second).String()
	}
	return st
}

// StartFolderScan 启动单个文件夹扫描
func (s *Scanner) StartFolderScan(folderID int64) error {
	s.mu.Lock()
	if s.state.Status == ScanStatusRunning {
		s.mu.Unlock()
		return fmt.Errorf("scan is already running")
	}

	// 初始化状态
	s.state = ScanState{
		Status:       ScanStatusRunning,
		StartTime:    time.Now(),
		CurrentStage: "initializing",
		FolderID:     folderID,
	}

	// 创建上下文
	ctx, cancel := context.WithCancel(context.Background())
	s.cancelFunc = cancel
	s.mu.Unlock()

	go s.runFolderScan(ctx, folderID)
	return nil
}

// Stop 停止当前扫描
func (s *Scanner) Stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cancelFunc != nil {
		s.cancelFunc()
		s.cancelFunc = nil
		// 状态更新会在 runFolderScan 的 defer 中处理，或者在这里强制设为 stopped
		// 但为了保证逻辑完整性，最好让 worker 自己退出
	}
}

// AnalyzeDuplicates 分析重复文件（补全 MD5）
func (s *Scanner) AnalyzeDuplicates() error {
	s.mu.Lock()
	if s.state.Status == ScanStatusRunning {
		s.mu.Unlock()
		return fmt.Errorf("scan is already running")
	}
	
	s.state = ScanState{
		Status:       ScanStatusRunning,
		StartTime:    time.Now(),
		CurrentStage: "analyzing",
	}
	
	ctx, cancel := context.WithCancel(context.Background())
	s.cancelFunc = cancel
	s.mu.Unlock()

	go s.runAnalysis(ctx)
	return nil
}

// AnalyzeDeep 深度查重（去除 EXIF）
func (s *Scanner) AnalyzeDeep() error {
	s.mu.Lock()
	if s.state.Status == ScanStatusRunning {
		s.mu.Unlock()
		return fmt.Errorf("scan is already running")
	}
	
	s.state = ScanState{
		Status:       ScanStatusRunning,
		StartTime:    time.Now(),
		CurrentStage: "analyzing_deep",
	}
	
	ctx, cancel := context.WithCancel(context.Background())
	s.cancelFunc = cancel
	s.mu.Unlock()

	go s.runDeepAnalysis(ctx)
	return nil
}

// runFolderScan 执行单文件夹扫描流程
func (s *Scanner) runFolderScan(ctx context.Context, folderID int64) {
	var err error
	defer func() {
		s.mu.Lock()
		if err != nil {
			if err == context.Canceled {
				s.state.Status = ScanStatusIdle // 取消视为回到 Idle
				s.state.Error = "cancelled"
				log.Printf("Scan cancelled for folder %d", folderID)
			} else {
				s.state.Status = ScanStatusError
				s.state.Error = err.Error()
				log.Printf("Scan failed for folder %d: %v", folderID, err)
			}
			// 更新数据库状态为 Error 或 Idle
			s.db.Exec("UPDATE folders SET status = ? WHERE id = ?", "error", folderID)
		} else {
			s.state.Status = ScanStatusDone
			s.state.Duration = time.Since(s.state.StartTime).Round(time.Second).String()
			s.state.CurrentPath = ""
			log.Printf("Scan completed for folder %d in %s", folderID, s.state.Duration)
			
			// 更新数据库状态为 Idle (完成)
			s.db.Exec("UPDATE folders SET status = ?, scanned_at = ?, file_count = ?, size = ? WHERE id = ?", 
				"idle", time.Now(), s.state.TotalFiles, s.state.ScannedSize, folderID)
		}
		s.cancelFunc = nil // 清理
		s.mu.Unlock()
	}()

	// 1. 获取文件夹信息
	var f folder
	var excl, exts string
	err = s.db.QueryRow("SELECT id, path, exclude_paths, extensions FROM folders WHERE id = ?", folderID).Scan(&f.ID, &f.Path, &excl, &exts)
	if err != nil {
		return
	}
	_ = json.Unmarshal([]byte(excl), &f.ExcludePaths)
	_ = json.Unmarshal([]byte(exts), &f.Extensions)

	// 更新数据库状态为 Scanning
	if _, err = s.db.Exec("UPDATE folders SET status = 'scanning' WHERE id = ?", folderID); err != nil {
		return
	}

	// 2. 清理该文件夹的旧文件记录
	if _, err = s.db.Exec("DELETE FROM files WHERE folder_id = ?", folderID); err != nil {
		return
	}

	// 3. 遍历文件
	s.updateState(func(st *ScanState) { st.CurrentStage = "indexing" })

	tx, err := s.db.Begin()
	if err != nil {
		return
	}
	defer tx.Rollback()

	stmt, err := tx.Prepare("INSERT INTO files (folder_id, path, filename, size, modified_at, md5, created_at) VALUES (?, ?, ?, ?, ?, '', ?)")
	if err != nil {
		return
	}
	defer stmt.Close()

	batchSize := 0
	const maxBatch = 1000

	err = filepath.WalkDir(f.Path, func(path string, d os.DirEntry, walkErr error) error {
		// 检查 Context 取消
		select {
		case <-ctx.Done():
			return context.Canceled
		default:
		}

		if walkErr != nil {
			log.Printf("Error accessing %s: %v", path, walkErr)
			return nil
		}

		if d.IsDir() {
			if d.Name() == ".removed" {
				return filepath.SkipDir
			}
			for _, excl := range f.ExcludePaths {
				if strings.Contains(path, excl) {
					return filepath.SkipDir
				}
			}
			return nil
		}

		// 扩展名过滤
		if len(f.Extensions) > 0 {
			ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(path)), ".")
			found := false
			for _, e := range f.Extensions {
				if e == ext {
					found = true
					break
				}
			}
			if !found {
				return nil
			}
		}

		info, err := d.Info()
		if err != nil {
			return nil
		}

		s.updateState(func(st *ScanState) {
			st.TotalFiles++
			st.ScannedSize += info.Size()
			st.CurrentPath = path
		})

		_, err = stmt.Exec(f.ID, path, d.Name(), info.Size(), info.ModTime(), time.Now().UTC())
		if err != nil {
			return err
		}

		batchSize++
		if batchSize >= maxBatch {
			if err := tx.Commit(); err != nil {
				return err
			}
			tx, err = s.db.Begin()
			if err != nil {
				return err
			}
			stmt, err = tx.Prepare("INSERT INTO files (folder_id, path, filename, size, modified_at, md5, created_at) VALUES (?, ?, ?, ?, ?, '', ?)")
			if err != nil {
				return err
			}
			batchSize = 0
		}
		return nil
	})

	if err != nil {
		return
	}

	if err = tx.Commit(); err != nil {
		return
	}
}

// runAnalysis 执行查重分析（计算 MD5）
func (s *Scanner) runAnalysis(ctx context.Context) {
	var err error
	defer func() {
		s.mu.Lock()
		if err != nil {
			if err == context.Canceled {
				s.state.Status = ScanStatusIdle
				s.state.Error = "cancelled"
			} else {
				s.state.Status = ScanStatusError
				s.state.Error = err.Error()
			}
		} else {
			s.state.Status = ScanStatusDone
			s.state.Duration = time.Since(s.state.StartTime).Round(time.Second).String()
		}
		s.cancelFunc = nil
		s.mu.Unlock()
	}()

	s.updateState(func(st *ScanState) { st.CurrentStage = "hashing" })

	// 找出所有潜在重复（大小相同且数量 > 1）且 MD5 为空的文件
	// 注意：这里是跨文件夹查找
	rows, err := s.db.Query(`
		SELECT id, path FROM files 
		WHERE size IN (
			SELECT size FROM files GROUP BY size HAVING COUNT(*) > 1
		) AND size > 0 AND md5 = ''
	`)
	if err != nil {
		return
	}
	defer rows.Close()

	type fileJob struct {
		ID   int64
		Path string
	}
	var jobs []fileJob
	for rows.Next() {
		var j fileJob
		if err := rows.Scan(&j.ID, &j.Path); err == nil {
			jobs = append(jobs, j)
		}
	}
	rows.Close()

	s.updateState(func(st *ScanState) {
		st.HashTotal = int64(len(jobs))
		st.Processed = 0
	})

	if len(jobs) == 0 {
		return // 没有需要计算的文件
	}

	// 并发计算 MD5
	jobChan := make(chan fileJob, 100)
	var wg sync.WaitGroup
	workers := 4

	type hashResult struct {
		ID  int64
		MD5 string
		Err error
	}
	resChan := make(chan hashResult, 100)

	// 启动 Workers
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for job := range jobChan {
				select {
				case <-ctx.Done():
					return
				default:
					hash, err := computeMD5(job.Path)
					resChan <- hashResult{ID: job.ID, MD5: hash, Err: err}
				}
			}
		}()
	}

	// 启动结果写入器
	doneChan := make(chan error)
	go func() {
		tx, err := s.db.Begin()
		if err != nil {
			doneChan <- err
			return
		}
		stmt, err := tx.Prepare("UPDATE files SET md5 = ? WHERE id = ?")
		if err != nil {
			tx.Rollback()
			doneChan <- err
			return
		}
		defer stmt.Close()

		count := 0
		for res := range resChan {
			if res.Err != nil {
				log.Printf("Hash error for file %d: %v", res.ID, res.Err)
				continue
			}
			if _, err := stmt.Exec(res.MD5, res.ID); err != nil {
				log.Printf("Update hash error: %v", err)
			}
			count++
			if count%50 == 0 {
				s.updateState(func(st *ScanState) { st.Processed = int64(count) })
				// 批量提交以防止事务过大
				tx.Commit()
				tx, _ = s.db.Begin()
				stmt, _ = tx.Prepare("UPDATE files SET md5 = ? WHERE id = ?")
			}
		}
		if err := tx.Commit(); err != nil {
			doneChan <- err
			return
		}
		doneChan <- nil
	}()

	// 发送任务
	go func() {
		for _, job := range jobs {
			select {
			case <-ctx.Done():
				break
			case jobChan <- job:
			}
		}
		close(jobChan)
	}()

	wg.Wait()
	close(resChan)
	err = <-doneChan
}

// runDeepAnalysis 执行深度查重分析（去除 EXIF）
func (s *Scanner) runDeepAnalysis(ctx context.Context) {
	var err error
	defer func() {
		s.mu.Lock()
		if err != nil {
			if err == context.Canceled {
				s.state.Status = ScanStatusIdle
				s.state.Error = "cancelled"
			} else {
				s.state.Status = ScanStatusError
				s.state.Error = err.Error()
			}
		} else {
			s.state.Status = ScanStatusDone
			s.state.Duration = time.Since(s.state.StartTime).Round(time.Second).String()
		}
		s.cancelFunc = nil
		s.mu.Unlock()
	}()

	s.updateState(func(st *ScanState) { st.CurrentStage = "hashing_deep" })

	// 1. 找出所有文件（size > 0）且 content_size 为 -1 的（未处理过的）
	// 我们分两步走：
	// 第一步：计算 content_size（内存中去除 EXIF 后的大小）
	// 第二步：根据 content_size 分组，对 content_size 相同的组计算 content_hash
	
	// --- 第一步：计算 Content Size ---
	s.updateState(func(st *ScanState) { st.CurrentStage = "calculating_content_size" })
	
	rows, err := s.db.Query("SELECT id, path, size FROM files WHERE content_size = -1 AND size > 0")
	if err != nil {
		return
	}
	defer rows.Close()

	type sizeJob struct {
		ID   int64
		Path string
		Size int64
	}
	var sizeJobs []sizeJob
	for rows.Next() {
		var j sizeJob
		if err := rows.Scan(&j.ID, &j.Path, &j.Size); err == nil {
			sizeJobs = append(sizeJobs, j)
		}
	}
	rows.Close()

	if len(sizeJobs) > 0 {
		s.updateState(func(st *ScanState) {
			st.HashTotal = int64(len(sizeJobs))
			st.Processed = 0
		})

		sizeJobChan := make(chan sizeJob, 100)
		var wgSize sync.WaitGroup
		workers := 8 // Size 计算主要是 I/O，可以多一点并发

		type sizeResult struct {
			ID          int64
			ContentSize int64
			Err         error
		}
		sizeResChan := make(chan sizeResult, 100)

		for i := 0; i < workers; i++ {
			wgSize.Add(1)
			go func() {
				defer wgSize.Done()
				for job := range sizeJobChan {
					select {
					case <-ctx.Done():
						return
					default:
						cSize, err := computeContentSize(job.Path, job.Size)
						sizeResChan <- sizeResult{ID: job.ID, ContentSize: cSize, Err: err}
					}
				}
			}()
		}

		sizeDoneChan := make(chan error)
		go func() {
			tx, err := s.db.Begin()
			if err != nil {
				sizeDoneChan <- err
				return
			}
			stmt, err := tx.Prepare("UPDATE files SET content_size = ? WHERE id = ?")
			if err != nil {
				tx.Rollback()
				sizeDoneChan <- err
				return
			}
			defer stmt.Close()

			count := 0
			for res := range sizeResChan {
				if res.Err != nil {
					log.Printf("Content size error for file %d: %v", res.ID, res.Err)
					continue
				}
				if _, err := stmt.Exec(res.ContentSize, res.ID); err != nil {
					log.Printf("Update content_size error: %v", err)
				}
				count++
				if count%100 == 0 {
					s.updateState(func(st *ScanState) { st.Processed = int64(count) })
					tx.Commit()
					tx, _ = s.db.Begin()
					stmt, _ = tx.Prepare("UPDATE files SET content_size = ? WHERE id = ?")
				}
			}
			if err := tx.Commit(); err != nil {
				sizeDoneChan <- err
				return
			}
			sizeDoneChan <- nil
		}()

		go func() {
			for _, job := range sizeJobs {
				select {
				case <-ctx.Done():
					break
				case sizeJobChan <- job:
				}
			}
			close(sizeJobChan)
		}()

		wgSize.Wait()
		close(sizeResChan)
		if err := <-sizeDoneChan; err != nil {
			log.Printf("Size update failed: %v", err)
			return
		}
	}
	
	// --- 第二步：基于 content_size 查重并计算 Content Hash ---
	s.updateState(func(st *ScanState) { st.CurrentStage = "hashing_deep" })

	// 查询 content_size 相同且数量 > 1 的文件，且 content_hash 为空的
	rows, err = s.db.Query(`
		SELECT id, path, md5 
		FROM files 
		WHERE content_size IN (
			SELECT content_size FROM files 
			WHERE content_size > 0 
			GROUP BY content_size 
			HAVING COUNT(*) > 1
		) AND content_hash = ''
	`)
	if err != nil {
		return
	}
	defer rows.Close()

	type fileJob struct {
		ID   int64
		Path string
		MD5  string
	}
	var jobs []fileJob
	for rows.Next() {
		var j fileJob
		if err := rows.Scan(&j.ID, &j.Path, &j.MD5); err == nil {
			jobs = append(jobs, j)
		}
	}
	rows.Close()

	s.updateState(func(st *ScanState) {
		st.HashTotal = int64(len(jobs))
		st.Processed = 0
	})

	if len(jobs) == 0 {
		return
	}

	jobChan := make(chan fileJob, 100)
	var wg sync.WaitGroup
	workers := 4 // Hash 计算比较耗 CPU

	type hashResult struct {
		ID   int64
		Hash string
		Err  error
	}
	resChan := make(chan hashResult, 100)

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for job := range jobChan {
				select {
				case <-ctx.Done():
					return
				default:
					hash, err := computeContentHash(job.Path, job.MD5)
					resChan <- hashResult{ID: job.ID, Hash: hash, Err: err}
				}
			}
		}()
	}

	doneChan := make(chan error)
	go func() {
		tx, err := s.db.Begin()
		if err != nil {
			doneChan <- err
			return
		}
		stmt, err := tx.Prepare("UPDATE files SET content_hash = ? WHERE id = ?")
		if err != nil {
			tx.Rollback()
			doneChan <- err
			return
		}
		defer stmt.Close()

		count := 0
		for res := range resChan {
			if res.Err != nil {
				// 记录错误但继续
				log.Printf("Deep hash error for file %d: %v", res.ID, res.Err)
				continue
			}
			if _, err := stmt.Exec(res.Hash, res.ID); err != nil {
				log.Printf("Update content_hash error: %v", err)
			}
			count++
			if count%50 == 0 {
				s.updateState(func(st *ScanState) { st.Processed = int64(count) })
				tx.Commit()
				tx, _ = s.db.Begin()
				stmt, _ = tx.Prepare("UPDATE files SET content_hash = ? WHERE id = ?")
			}
		}
		if err := tx.Commit(); err != nil {
			doneChan <- err
			return
		}
		doneChan <- nil
	}()

	go func() {
		for _, job := range jobs {
			select {
			case <-ctx.Done():
				break
			case jobChan <- job:
			}
		}
		close(jobChan)
	}()

	wg.Wait()
	close(resChan)
	err = <-doneChan
}

// computeContentSize 计算去除 EXIF 后的大小（仅内存计算）
func computeContentSize(path string, originalSize int64) (int64, error) {
	ext := strings.ToLower(filepath.Ext(path))
	
	// JPG/PNG: 使用 go-exif-remove 库 (简单且有效)
	if ext == ".jpg" || ext == ".jpeg" || ext == ".png" {
		data, err := os.ReadFile(path)
		if err != nil {
			return originalSize, err
		}
		
		// 尝试去除 EXIF
		noExifData, err := exifremove.Remove(data)
		if err != nil {
			return originalSize, nil
		}
		return int64(len(noExifData)), nil
	}
	
	// HEIC / MOV / MP4:
	// 鉴于 Go 处理这些复杂格式去除 EXIF 困难（无成熟库支持重新封装），
	// 我们目前采取保守策略：**不处理**，直接返回原始大小。
	// 这意味着这些格式只能按原始 MD5 查重。
	// 后续如果引入 ffmpeg 绑定，可以解开此限制。
	
	return originalSize, nil
}

// computeContentHash 计算内容哈希（去除 EXIF）
func computeContentHash(path string, existingMD5 string) (string, error) {
	ext := strings.ToLower(filepath.Ext(path))
	
	// JPG/PNG
	if ext == ".jpg" || ext == ".jpeg" || ext == ".png" {
		data, err := os.ReadFile(path)
		if err != nil {
			return "", err
		}
		
		noExifData, err := exifremove.Remove(data)
		if err != nil {
			if existingMD5 != "" {
				return existingMD5, nil
			}
			h := md5.New()
			h.Write(data)
			return hex.EncodeToString(h.Sum(nil)), nil
		}
		
		h := md5.New()
		h.Write(noExifData)
		return hex.EncodeToString(h.Sum(nil)), nil
	}
	
	// HEIC / MOV / MP4 / Others:
	// 直接计算原始 MD5
	if existingMD5 != "" {
		return existingMD5, nil
	}
	return computeMD5(path)
}

func (s *Scanner) updateState(fn func(*ScanState)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn(&s.state)
}

// computeMD5 计算文件 MD5
func computeMD5(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()

	h := md5.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
