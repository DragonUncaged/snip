import type { NextConfig } from "next";

// Local settings live in the repo root's .env, shared with the Go server. Only
// NEXT_PUBLIC_* values can end up in the bundle. In CI and Docker there is no
// file and real environment variables are used.
try {
  process.loadEnvFile("../.env");
} catch {}

// The production build is a static export that gets embedded into the Go
// binary, so the app and API share one origin. During `next dev`, rewrites
// proxy API calls to the Go server instead (rewrites are unsupported with
// `output: "export"`, hence the env switch).
const isExport = process.env.NEXT_OUTPUT === "export";

const nextConfig: NextConfig = {
  output: isExport ? "export" : undefined,
  images: { unoptimized: true },
  ...(isExport
    ? {}
    : {
        async rewrites() {
          return [
            {
              source: "/api/:path*",
              destination: "http://localhost:8080/api/:path*",
            },
          ];
        },
      }),
};

export default nextConfig;
