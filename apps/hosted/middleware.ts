import { NextResponse, type NextRequest } from "next/server";

const legacyRoutes: Record<string, string> = {
  "/signup": "/register",
  "/account": "/product",
  "/organizations": "/admin",
};

export function middleware(request: NextRequest) {
  const target = legacyRoutes[request.nextUrl.pathname];
  if (!target) return NextResponse.next();
  const url = request.nextUrl.clone();
  url.pathname = target;
  return NextResponse.redirect(url, 308);
}

export const config = { matcher: ["/signup", "/account", "/organizations"] };
