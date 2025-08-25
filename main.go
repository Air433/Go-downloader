package main

import (
	"bufio"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	// 添加strconv包到这里
)

// 移除下面的重复import块
// // 在import部分添加strconv包
// import (
// 	// 保留原有导入
// 	"strconv"
// )

// DownloadTask 表示一个下载任务
type DownloadTask struct {
	URL         string
	OutputDir   string
	Filename    string
	TotalSize   int64
	NumThreads  int
	Progress    float64
	Status      string // 可能的状态: waiting, downloading, paused, completed, error
	downloading bool
	pauseChan   chan struct{}
	resumeChan  chan struct{}
	quitChan    chan struct{}
	mutex       sync.Mutex
}

// DownloadManager 管理所有下载任务
type DownloadManager struct {
	tasks []*DownloadTask
	mutex sync.Mutex
}

// NewDownloadManager 创建新的下载管理器
func NewDownloadManager() *DownloadManager {
	return &DownloadManager{
		tasks: []*DownloadTask{},
	}
}

// NewDownloadTask 创建新的下载任务
func NewDownloadTask(url, outputDir string, numThreads int) (*DownloadTask, error) {
	// 获取文件名
	filename := getFilenameFromURL(url)
	if filename == "" {
		return nil, fmt.Errorf("无法从URL获取文件名")
	}

	// 检查文件是否已存在
	outputPath := filepath.Join(outputDir, filename)
	if _, err := os.Stat(outputPath); err == nil {
		return nil, fmt.Errorf("文件已存在: %s", outputPath)
	}

	// 获取文件大小
	totalSize, err := getFileSize(url)
	if err != nil {
		return nil, err
	}

	return &DownloadTask{
		URL:        url,
		OutputDir:  outputDir,
		Filename:   filename,
		TotalSize:  totalSize,
		NumThreads: numThreads,
		Progress:   0,
		Status:     "waiting",
		pauseChan:  make(chan struct{}),
		resumeChan: make(chan struct{}),
		quitChan:   make(chan struct{}),
	}, nil
}

// 添加任务到管理器
func (dm *DownloadManager) AddTask(task *DownloadTask) {
	dm.mutex.Lock()
	defer dm.mutex.Unlock()
	dm.tasks = append(dm.tasks, task)
}

// 从URL获取文件名
func getFilenameFromURL(url string) string {
	parts := strings.Split(url, "/")
	if len(parts) > 0 {
		filename := parts[len(parts)-1]
		if strings.Contains(filename, ".") {
			return filename
		}
	}
	return fmt.Sprintf("download_%d", time.Now().Unix())
}

// 获取文件大小
func getFileSize(url string) (int64, error) {
	resp, err := http.Head(url)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		return 0, fmt.Errorf("无法获取文件信息，状态码: %d", resp.StatusCode)
	}

	return resp.ContentLength, nil
}

// 开始下载
func (dt *DownloadTask) Start() {
	dt.mutex.Lock()
	if dt.Status == "downloading" {
		dt.mutex.Unlock()
		return
	}
	dt.Status = "downloading"
	dt.downloading = true
	dt.mutex.Unlock()

	go dt.download()
}

// 暂停下载
func (dt *DownloadTask) Pause() {
	dt.mutex.Lock()
	defer dt.mutex.Unlock()

	if dt.Status == "downloading" {
		dt.Status = "paused"
		dt.downloading = false
		dt.pauseChan <- struct{}{}
	}
}

// 继续下载
func (dt *DownloadTask) Resume() {
	dt.mutex.Lock()
	defer dt.mutex.Unlock()

	if dt.Status == "paused" {
		dt.Status = "downloading"
		dt.downloading = true
		dt.resumeChan <- struct{}{}
	}
}

// 取消下载
func (dt *DownloadTask) Cancel() {
	dt.mutex.Lock()
	defer dt.mutex.Unlock()

	dt.Status = "cancelled"
	dt.downloading = false
	dt.quitChan <- struct{}{}
}

// 下载文件
func (dt *DownloadTask) download() {
	outputPath := filepath.Join(dt.OutputDir, dt.Filename)
	tempDir := filepath.Join(dt.OutputDir, "."+dt.Filename+".parts")

	// 创建临时目录
	if err := os.MkdirAll(tempDir, 0755); err != nil {
		dt.Status = "error"
		fmt.Printf("创建临时目录失败: %v\n", err)
		return
	}
	defer os.RemoveAll(tempDir)

	// 计算每个线程下载的大小
	partSize := dt.TotalSize / int64(dt.NumThreads)
	var wg sync.WaitGroup

	// 启动多个下载线程
	for i := 0; i < dt.NumThreads; i++ {
		wg.Add(1)
		start := int64(i) * partSize
		end := start + partSize - 1

		// 最后一个线程处理剩余部分
		if i == dt.NumThreads-1 {
			end = dt.TotalSize - 1
		}

		go func(threadID int, start, end int64) {
			defer wg.Done()
			dt.downloadPart(threadID, start, end, tempDir)
		}(i, start, end)
	}

	// 等待所有线程完成
	wg.Wait()

	// 检查是否被取消
	select {
	case <-dt.quitChan:
		os.Remove(outputPath)
		return
	default:
	}

	// 合并所有部分
	if err := dt.mergeParts(tempDir, outputPath); err != nil {
		dt.Status = "error"
		fmt.Printf("合并文件失败: %v\n", err)
		return
	}

	dt.mutex.Lock()
	dt.Progress = 100
	dt.Status = "completed"
	dt.downloading = false
	dt.mutex.Unlock()

	fmt.Printf("下载完成: %s\n", outputPath)
}

// 下载文件的一部分
func (dt *DownloadTask) downloadPart(threadID int, start, end int64, tempDir string) {
	partFile := filepath.Join(tempDir, fmt.Sprintf("part_%d", threadID))

	// 检查是否已有部分下载
	var currentStart int64 = start
	if _, err := os.Stat(partFile); err == nil {
		if fi, err := os.Stat(partFile); err == nil {
			currentStart = start + fi.Size()
			if currentStart > end {
				return // 该部分已完成
			}
		}
	}

	// 打开文件，以追加模式
	file, err := os.OpenFile(partFile, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		fmt.Printf("线程 %d 打开文件失败: %v\n", threadID, err)
		return
	}
	defer file.Close()

	// 创建请求
	req, err := http.NewRequest("GET", dt.URL, nil)
	if err != nil {
		fmt.Printf("线程 %d 创建请求失败: %v\n", threadID, err)
		return
	}

	// 设置Range头，实现断点续传
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", currentStart, end))

	// 发送请求
	client := &http.Client{}
	resp, err := client.Do(req)
	if err != nil {
		fmt.Printf("线程 %d 发送请求失败: %v\n", threadID, err)
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		fmt.Printf("线程 %d 服务器返回错误: %s\n", threadID, resp.Status)
		return
	}

	// 读取响应并写入文件
	buffer := make([]byte, 4096)
	totalWritten := int64(0)
	reader := bufio.NewReader(resp.Body)

	for {
		// 检查是否需要暂停或退出
		select {
		case <-dt.pauseChan:
			// 等待继续信号
			<-dt.resumeChan
		case <-dt.quitChan:
			return
		default:
			// 继续下载
		}

		n, err := reader.Read(buffer)
		if n > 0 {
			if _, writeErr := file.Write(buffer[:n]); writeErr != nil {
				fmt.Printf("线程 %d 写入文件失败: %v\n", threadID, writeErr)
				return
			}
			totalWritten += int64(n)

			// 更新进度
			dt.mutex.Lock()
			dt.Progress = (float64(totalWritten) / float64(dt.TotalSize)) * 100
			dt.mutex.Unlock()
		}

		if err != nil {
			if err == io.EOF {
				break
			}
			fmt.Printf("线程 %d 读取数据失败: %v\n", threadID, err)
			return
		}
	}
}

// 合并所有下载部分
func (dt *DownloadTask) mergeParts(tempDir, outputPath string) error {
	outputFile, err := os.Create(outputPath)
	if err != nil {
		return err
	}
	defer outputFile.Close()

	for i := 0; i < dt.NumThreads; i++ {
		partFile := filepath.Join(tempDir, fmt.Sprintf("part_%d", i))
		file, err := os.Open(partFile)
		if err != nil {
			return err
		}

		if _, err := io.Copy(outputFile, file); err != nil {
			file.Close()
			return err
		}
		file.Close()
	}

	return nil
}

// 显示下载进度
func (dt *DownloadTask) PrintProgress() {
	dt.mutex.Lock()
	defer dt.mutex.Unlock()
	fmt.Printf("\r%s: %.2f%% 状态: %s", dt.Filename, dt.Progress, dt.Status)
}

// 在main函数开头添加
func main() {
	// 解析命令行参数
	url := flag.String("url", "", "要下载的文件URL")
	outputDir := flag.String("dir", ".", "下载文件保存目录")
	threads := flag.Int("threads", 4, "下载线程数")
	gui := flag.Bool("gui", false, "启动图形界面")
	flag.Parse()

	// 如果指定了-gui参数，则启动图形界面
	if *gui {
		RunGUI()
		return
	}

	if *url == "" {
		fmt.Println("请提供要下载的URL，使用 --url 参数")
		return
	}

	// 创建下载管理器
	manager := NewDownloadManager()

	// 创建下载任务
	task, err := NewDownloadTask(*url, *outputDir, *threads)
	if err != nil {
		fmt.Printf("创建下载任务失败: %v\n", err)
		return
	}

	// 添加任务到管理器
	manager.AddTask(task)

	// 开始下载
	fmt.Printf("开始下载: %s\n", task.Filename)
	fmt.Printf("文件大小: %.2f MB\n", float64(task.TotalSize)/1024/1024)
	task.Start()

	// 显示进度
	progressTicker := time.NewTicker(1 * time.Second)
	defer progressTicker.Stop()

	// 等待用户输入命令
	go func() {
		scanner := bufio.NewScanner(os.Stdin)
		for scanner.Scan() {
			cmd := strings.TrimSpace(scanner.Text())
			switch cmd {
			case "pause":
				task.Pause()
				fmt.Println("\n下载已暂停")
			case "resume":
				task.Resume()
				fmt.Println("\n下载已继续")
			case "cancel":
				task.Cancel()
				fmt.Println("\n下载已取消")
				return
			case "status":
				task.PrintProgress()
				fmt.Println()
			default:
				fmt.Println("\n支持的命令: pause, resume, cancel, status")
			}
		}
	}()

	// 监控下载进度
	for {
		select {
		case <-progressTicker.C:
			task.PrintProgress()
			if task.Status == "completed" || task.Status == "error" || task.Status == "cancelled" {
				fmt.Println()
				return
			}
		}
	}
}
