/**
 * Axivow 开发代理：将前端 /api 请求转发到本地 Backend。
 * 生产环境由 NGINX 同源反向代理，不经过此配置。
 */
export default {
  dev: {
    '/api/': {
      target: 'http://127.0.0.1:8080',
      // 保留浏览器看到的 Host，Backend 生成安装脚本时才能得到 VM/外部
      // 访问者可达的 BASE_URL，而不是 127.0.0.1。
      changeOrigin: false,
    },
  },
};
