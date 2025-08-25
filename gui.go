package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"
)

// 创建GUI界面
func RunGUI() {
	// 创建应用程序
	myApp := app.New()
	myWindow := myApp.NewWindow("Go下载管理器")
	myWindow.Resize(fyne.NewSize(600, 400))

	// URL输入框
	urlEntry := widget.NewEntry()
	urlEntry.SetPlaceHolder("输入下载URL...")

	// 下载目录选择
	dirEntry := widget.NewEntry()
	dirEntry.SetText("./downloads")
	dirButton := widget.NewButton("浏览...", func() {
		dialog.ShowFolderOpen(func(uri fyne.ListableURI, err error) {
			if err == nil && uri != nil {
				dirEntry.SetText(uri.Path())
			}
		}, myWindow)
	})

	// 线程数选择
	threadsEntry := widget.NewEntry()
	threadsEntry.SetText("4")
	threadsEntry.Validator = func(s string) error {
		// 验证是否为数字
		if s == "" {
			return nil
		}
		for _, c := range s {
			if c < '0' || c > '9' {
				return fmt.Errorf("请输入有效的数字")
			}
		}
		return nil
	}

	// 下载进度条
	progressBar := widget.NewProgressBar()
	progressBar.SetValue(0)

	// 状态标签
	statusLabel := widget.NewLabel("就绪")

	// 当前下载任务
	var currentTask *DownloadTask

	// 开始下载按钮
	startButton := widget.NewButton("开始下载", func() {
		url := urlEntry.Text
		if url == "" {
			dialog.ShowError(fmt.Errorf("请输入下载URL"), myWindow)
			return
		}

		dir := dirEntry.Text
		if dir == "" {
			dialog.ShowError(fmt.Errorf("请选择下载目录"), myWindow)
			return
		}

		// 确保目录存在
		if err := os.MkdirAll(dir, 0755); err != nil {
			dialog.ShowError(fmt.Errorf("创建目录失败: "+err.Error()), myWindow)
			return
		}

		// 获取线程数
		threads := 4
		if threadsEntry.Text != "" {
			threadCount, err := strconv.Atoi(threadsEntry.Text)
			if err == nil && threadCount > 0 {
				threads = threadCount
			}
		}

		// 创建下载任务
		manager := NewDownloadManager()
		task, err := NewDownloadTask(url, dir, threads)
		if err != nil {
			dialog.ShowError(fmt.Errorf("创建下载任务失败: %w", err), myWindow)

			return
		}

		// 保存当前任务
		currentTask = task

		// 添加任务到管理器
		manager.AddTask(task)

		// 更新状态
		statusLabel.SetText("开始下载: " + task.Filename)

		// 开始下载
		task.Start()

		// 定期更新进度
		go func() {
			for {
				if task.Status == "completed" || task.Status == "error" || task.Status == "cancelled" {
					break
				}

				progressBar.SetValue(float64(task.Progress) / 100)
				statusLabel.SetText(fmt.Sprintf("%s: %.2f%%", task.Status, task.Progress))
				time.Sleep(1 * time.Second)
			}

			// 下载完成或出错
			if task.Status == "completed" {
				statusLabel.SetText("下载完成: " + task.Filename)
				dialog.ShowInformation("下载完成", "文件已成功下载到: "+filepath.Join(dir, task.Filename), myWindow)
			} else if task.Status == "error" {
				statusLabel.SetText("下载失败")
			} else if task.Status == "cancelled" {
				statusLabel.SetText("下载已取消")
			}

			progressBar.SetValue(float64(task.Progress) / 100)
		}()
	})

	// 暂停/继续按钮
	var pauseButton *widget.Button
	pauseButton = widget.NewButton("暂停", func() {
		if currentTask != nil {
			if currentTask.Status == "downloading" {
				currentTask.Pause()
				pauseButton.SetText("继续")
			} else if currentTask.Status == "paused" {
				currentTask.Resume()
				pauseButton.SetText("暂停")
			}
		}
	})

	// 取消按钮
	cancelButton := widget.NewButton("取消", func() {
		if currentTask != nil && currentTask.Status != "completed" && currentTask.Status != "cancelled" {
			currentTask.Cancel()
			statusLabel.SetText("下载已取消")
		}
	})

	// 布局
	content := container.NewVBox(
		widget.NewLabel("下载URL:"),
		urlEntry,
		container.NewBorder(nil, nil, nil, dirButton, dirEntry),
		widget.NewLabel("线程数:"),
		threadsEntry,
		progressBar,
		statusLabel,
		container.NewHBox(startButton, pauseButton, cancelButton),
	)

	myWindow.SetContent(content)
	myWindow.ShowAndRun()
}
