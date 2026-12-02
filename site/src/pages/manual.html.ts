import manual from "../../../truss/manual.html?raw";

export function GET() {
  return new Response(manual, { headers: { "Content-Type": "text/html; charset=utf-8" } });
}
