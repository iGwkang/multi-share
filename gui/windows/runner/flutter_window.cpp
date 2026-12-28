#include "flutter_window.h"

#include <optional>

#include "flutter/generated_plugin_registrant.h"

namespace {
// 将 WM_CLOSE 延迟到消息循环顶层再执行 DestroyWindow，避免 cnativeapi 在
// Dart FFI (native_event_delivery_complete) 回调栈内同步 SendMessageW(WM_CLOSE)
// 时在 Dart Isolate 尚未退出前销毁 FlutterEngine，触发 Dart_EnterIsolate 崩溃。
constexpr UINT kDeferredCloseMessage = WM_APP + 0x4D53;
}  // namespace

FlutterWindow::FlutterWindow(const flutter::DartProject& project)
    : project_(project) {}

FlutterWindow::~FlutterWindow() {}

bool FlutterWindow::OnCreate() {
  if (!Win32Window::OnCreate()) {
    return false;
  }

  RECT frame = GetClientArea();

  // The size here must match the window dimensions to avoid unnecessary surface
  // creation / destruction in the startup path.
  flutter_controller_ = std::make_unique<flutter::FlutterViewController>(
      frame.right - frame.left, frame.bottom - frame.top, project_);
  // Ensure that basic setup of the controller was successful.
  if (!flutter_controller_->engine() || !flutter_controller_->view()) {
    return false;
  }
  RegisterPlugins(flutter_controller_->engine());
  SetChildContent(flutter_controller_->view()->GetNativeWindow());

  flutter_controller_->engine()->SetNextFrameCallback([&]() {
    this->Show();
  });

  // Flutter can complete the first frame before the "show window" callback is
  // registered. The following call ensures a frame is pending to ensure the
  // window is shown. It is a no-op if the first frame hasn't completed yet.
  flutter_controller_->ForceRedraw();

  return true;
}

void FlutterWindow::OnDestroy() {
  if (flutter_controller_) {
    flutter_controller_ = nullptr;
  }

  Win32Window::OnDestroy();
}

LRESULT
FlutterWindow::MessageHandler(HWND hwnd, UINT const message,
                              WPARAM const wparam,
                              LPARAM const lparam) noexcept {
  // 在进入插件与 Flutter 分发前处理异步延迟销毁消息，确保不会在 Dart FFI 栈内重入销毁引擎。
  if (message == kDeferredCloseMessage) {
    deferred_close_posted_ = false;
    if (::IsWindow(hwnd)) {
      ::DestroyWindow(hwnd);
    }
    return 0;
  }

  // Give Flutter, including plugins, an opportunity to handle window messages.
  if (flutter_controller_) {
    std::optional<LRESULT> result =
        flutter_controller_->HandleTopLevelWindowProc(hwnd, message, wparam,
                                                      lparam);
    if (result) {
      return *result;
    }
  }

  switch (message) {
    case WM_CLOSE:
      if (!deferred_close_posted_) {
        deferred_close_posted_ = true;
        if (!::PostMessageW(hwnd, kDeferredCloseMessage, 0, 0)) {
          deferred_close_posted_ = false;
          ::DestroyWindow(hwnd);
        }
      }
      return 0;

    case WM_FONTCHANGE:
      if (flutter_controller_) {
        flutter_controller_->engine()->ReloadSystemFonts();
      }
      break;
  }

  return Win32Window::MessageHandler(hwnd, message, wparam, lparam);
}
