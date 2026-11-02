/**
 * Axivow 开发代理：将前端 /api 请求转发到本地 Backend。
 * 生产环境由 NGINX 同源反向代理，不经过此配置。
 */
export default {
  dev: {
    '/api/': {
      // localhost 优先解析到 ::1，并在不可用时回退 127.0.0.1；避免本机其他
      // 工具占用 127.0.0.1:8080 时把 API 请求劫持到非 Backend 进程。
      target: 'http://localhost:8080',
      // 保留浏览器看到的 Host，Backend 生成安装脚本时才能得到 VM/外部
      // 访问者可达的 BASE_URL，而不是 127.0.0.1。
      changeOrigin: false,
    },
  },
};
