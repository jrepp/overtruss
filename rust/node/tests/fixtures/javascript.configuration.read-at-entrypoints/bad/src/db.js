export function connect(url) {
  const { DB_POOL } = process.env;
  return { url: url ?? process.env['DATABASE_URL'], pool: DB_POOL };
}
