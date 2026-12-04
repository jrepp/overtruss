import tile from "../../../design/marks/overtruss-tile.svg?raw";

export function GET() {
  return new Response(tile, { headers: { "Content-Type": "image/svg+xml; charset=utf-8" } });
}
