// Tells users of browsers older than the platform supports (Chromium-based Edge and Chrome before 88, the old Edge,
// Internet Explorer) that pages may show or work incorrectly. Plain ES5, loaded as a classic script before the app.
(function () {
  var supported = false
  try {
    supported = !!(window.CSS && CSS.supports && CSS.supports('selector(:is(a))') && Array.prototype.flat && window.Promise)
  } catch (e) {
    supported = false
  }
  if (supported) return
  function show() {
    var bar = document.createElement('div')
    bar.setAttribute('role', 'alert')
    bar.style.cssText = 'position:fixed;top:0;left:0;right:0;z-index:99999;padding:8px 16px;background:#fff4e5;color:#7a4b00;' +
      'border-bottom:1px solid #f5c27a;font:14px/1.6 sans-serif;text-align:center'
    bar.textContent = '当前浏览器版本过低，部分页面可能显示或运行异常。请升级 Microsoft Edge 或 Chrome 到 88 及以上版本后使用。'
    document.body.appendChild(bar)
  }
  if (document.body) show()
  else document.addEventListener('DOMContentLoaded', show)
})()
