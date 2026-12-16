import { defineConfig } from "vite";

// G36-C1: two static pages, no framework. Dev proxies /api to the python
// backend (docker container port 19000 locally; override with VITE_API_UPSTREAM
// to iterate against a deploy host). Production serves frontend/dist/ at C5.
export default defineConfig({
  server: {
    proxy: {
      "/api": {
        target: process.env.VITE_API_UPSTREAM ?? "http://localhost:19000",
        changeOrigin: true,
      },
      "/assets": {
        target: process.env.VITE_API_UPSTREAM ?? "http://localhost:19000",
        changeOrigin: true,
      },
    },
  },
  build: {
    outDir: "dist",
    rollupOptions: {
      input: {
        main: new URL("./index.html", import.meta.url).pathname,
        dashboard: new URL("./dashboard.html", import.meta.url).pathname,
      },
    },
  },
});
