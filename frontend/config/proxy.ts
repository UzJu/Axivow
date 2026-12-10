/**
 * Axivow 开发代理：将前端 /api 请求转发到本地 Backend。
 * 生产环境由 NGINX 同源反向代理，不经过此配置。
 */
export default {
  dev: {
    '/api/': {
      // 原生本地开发直连 Backend HTTP 8080（固定端口）。使用 localhost 时
      // 优先解析 ::1，并在不可用时回退 127.0.0.1。
      target: 'http://localhost:8080',
      // 保留浏览器看到的 Host，Backend 生成安装脚本时才能得到 VM/外部
      // 访问者可达的 BASE_URL，而不是 127.0.0.1。
      changeOrigin: false,
    },
  },
};
