/** @type {import('next').NextConfig} */
const nextConfig = {
  poweredByHeader: false,
  typedRoutes: true,
  async rewrites() {
    return [
      {
        source: "/api/:path*",
        destination: `${process.env.PASSAGE_API_INTERNAL_URL ?? "http://passage:8080"}/api/:path*`,
      },
    ];
  },
};

export default nextConfig;
