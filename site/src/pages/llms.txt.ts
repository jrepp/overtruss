import guide from "../../../truss/llms.txt?raw";

export function GET() {
  return new Response(guide, { headers: { "Content-Type": "text/plain; charset=utf-8" } });
}
