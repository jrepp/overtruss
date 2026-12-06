import com.google.gson.Gson;
import java.io.IOException;
import java.nio.file.Path;
import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Set;

public final class JvmCli {
    private static final List<String> CODES = java.util.stream.Stream.concat(JavaChecks.SYNTAX.stream(),
            java.util.stream.Stream.of(JavacLint.CODE, KotlinImports.CODE)).toList();
    private static final Set<String> EXTENSIONS = Set.of(".java", ".kt", ".kts");

    private static OverTruss.Scan failed(String code, Exception e) {
        return new OverTruss.Scan(code, 0, List.of(), List.of(e.toString()));
    }

    private static List<OverTruss.Scan> scans(Path root, String selected, Map<String, String> excluded) {
        List<Path> sources;
        try {
            sources = OverTruss.sources(root, EXTENSIONS);
        } catch (IOException e) {
            return CODES.stream().filter(c -> selected == null || c.equals(selected)).map(c -> failed(c, e)).toList();
        }
        var results = new ArrayList<OverTruss.Scan>();
        var files = sources.stream().filter(f -> f.toString().endsWith(".java")).toList();
        var codes = CODES.stream().filter(c -> c.startsWith("java.") && (selected == null || c.equals(selected))).toList();
        if (files.isEmpty() && java.nio.file.Files.notExists(root.resolve("overtruss-java.properties"))) {
            codes.forEach(code -> excluded.put(code, "No Java sources under " + root));
        } else if (!codes.isEmpty()) {
            try {
                var policy = JavaPolicy.read(root);
                if (files.isEmpty()) codes.stream().filter(JavaChecks.SYNTAX::contains)
                        .forEach(code -> excluded.put(code, "No Java sources under " + root));
                if (codes.contains(JavaChecks.BOUNDARY) && policy.boundaries().isEmpty())
                    excluded.put(JavaChecks.BOUNDARY, "No forbidden package imports configured");
                if (codes.stream().anyMatch(JavaChecks.SYNTAX::contains)) {
                    JavaChecks.scan(root, files, policy).stream().filter(s -> codes.contains(s.code()) &&
                            !excluded.containsKey(s.code())).forEach(results::add);
                }
                if (codes.contains(JavacLint.CODE)) {
                    if (policy.javacSources() == null) excluded.put(JavacLint.CODE, "Set javac.sources to a compilation source root");
                    else results.add(JavacLint.scan(root, files, policy));
                }
            } catch (IOException | RuntimeException e) {
                for (var code : codes) {
                    if (!excluded.containsKey(code) && results.stream().noneMatch(s -> s.code().equals(code)))
                        results.add(failed(code, e));
                }
            }
        }
        if (selected == null || selected.equals(KotlinImports.CODE)) {
            var kotlin = sources.stream().filter(f -> !f.toString().endsWith(".java")).toList();
            if (kotlin.isEmpty()) excluded.put(KotlinImports.CODE, "No Kotlin sources under " + root);
            else try { results.add(KotlinImports.scan(root, kotlin)); }
            catch (IOException | RuntimeException e) { results.add(failed(KotlinImports.CODE, e)); }
        }
        return results;
    }

    private static Map<String, Object> outcome(OverTruss.Scan scan) {
        var out = new LinkedHashMap<String, Object>();
        out.put("truss_code", scan.code());
        out.put("status", !scan.errors().isEmpty() ? "not_run" : scan.findings().isEmpty() ? "pass" : "violation");
        out.put("existing_count", scan.findings().size());
        out.put("detail", scan.files() + " source files" +
                (scan.errors().isEmpty() ? "" : "\n" + String.join("\n", scan.errors())));
        out.put("sites", scan.findings().stream().map(f -> Map.of(
                "label", f.file() + ":" + f.line() + " " + f.message(),
                "count", 1, "files", List.of(f.file()))).toList());
        if (!scan.scope().isEmpty()) out.put("coverage_scope", Map.of("targets", List.of(scan.scope()),
                "complete", scan.errors().isEmpty()));
        return out;
    }

    private static int audit(Path root) {
        var outcomes = new ArrayList<Map<String, Object>>();
        var excluded = new ArrayList<Map<String, String>>();
        boolean incomplete = false;
        var reasons = new LinkedHashMap<String, String>();
        for (var result : scans(root, null, reasons)) {
            outcomes.add(outcome(result));
            incomplete |= !result.errors().isEmpty();
        }
        reasons.forEach((code, reason) -> excluded.add(Map.of("truss_code", code, "reason", reason)));
        System.out.println(new Gson().toJson(Map.of("schema", "truss-result/v1", "kind", "audit", "point", "nightly",
                "scope", Map.of("whole", true), "producer", Map.of("tool", "overtruss-jvm"),
                "outcomes", outcomes, "excluded", excluded)));
        return incomplete || outcomes.isEmpty() ? 1 : 0;
    }

    public static void main(String[] args) {
        if (args.length == 1 && args[0].equals("list")) {
            CODES.forEach(System.out::println);
            return;
        }
        if (args.length == 3) {
            Path root = Path.of(args[2]).toAbsolutePath().normalize();
            if (args[0].equals("check") && CODES.contains(args[1])) {
                var excluded = new LinkedHashMap<String, String>();
                var results = scans(root, args[1], excluded);
                if (!results.isEmpty()) System.exit(results.get(0).printCheck());
                System.err.println(excluded.get(args[1]));
                System.exit(2);
            }
            if (args[0].equals("audit") && args[1].equals("--json")) System.exit(audit(root));
        }
        System.err.println("Usage: overtruss-jvm list | check CODE SOURCE_DIRECTORY | audit --json SOURCE_DIRECTORY");
        System.exit(2);
    }
}
