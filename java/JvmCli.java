import com.google.gson.Gson;
import java.io.IOException;
import java.nio.file.Path;
import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Set;

public final class JvmCli {
    private static final List<String> CODES = List.of(OverTruss.CODE, KotlinImports.CODE);

    private static final Set<String> EXTENSIONS = Set.of(".java", ".kt", ".kts");

    private static OverTruss.Scan scan(Path root, String code, List<Path> sources) {
        try {
            boolean java = code.equals(OverTruss.CODE);
            var files = sources.stream().filter(p -> p.toString().endsWith(".java") == java).toList();
            return java ? OverTruss.scanJava(root, files) : KotlinImports.scan(root, files);
        } catch (IOException | RuntimeException e) {
            return new OverTruss.Scan(code, 0, List.of(), List.of(e.toString()));
        }
    }

    private static Map<String, Object> outcome(OverTruss.Scan scan) {
        var out = new LinkedHashMap<String, Object>();
        out.put("truss_code", scan.code());
        out.put("status", !scan.errors().isEmpty() ? "not_run" : scan.findings().isEmpty() ? "pass" : "violation");
        out.put("existing_count", scan.findings().size());
        out.put("detail", scan.files() + " source files" +
                (scan.errors().isEmpty() ? "" : "\n" + String.join("\n", scan.errors())));
        out.put("sites", scan.findings().stream().map(f -> Map.of(
                "label", f.file() + ":" + f.line() + " " + f.imported(),
                "count", 1, "files", List.of(f.file()))).toList());
        return out;
    }

    private static int audit(Path root) {
        var outcomes = new ArrayList<Map<String, Object>>();
        var excluded = new ArrayList<Map<String, String>>();
        boolean incomplete = false;
        List<Path> sources = List.of();
        String discoveryError = null;
        try {
            sources = OverTruss.sources(root, EXTENSIONS);
        } catch (IOException e) {
            discoveryError = e.toString();
        }
        for (String code : CODES) {
            var result = discoveryError == null ? scan(root, code, sources) :
                    new OverTruss.Scan(code, 0, List.of(), List.of(discoveryError));
            if (result.files() == 0 && result.errors().isEmpty()) {
                excluded.add(Map.of("truss_code", code, "reason", "No matching sources under " + root));
                continue;
            }
            outcomes.add(outcome(result));
            incomplete |= !result.errors().isEmpty();
        }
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
                try {
                    System.exit(scan(root, args[1], OverTruss.sources(root, EXTENSIONS)).printCheck());
                } catch (IOException e) {
                    System.err.println(e.getMessage());
                    System.exit(2);
                }
            }
            if (args[0].equals("audit") && args[1].equals("--json")) System.exit(audit(root));
        }
        System.err.println("Usage: overtruss-jvm list | check CODE SOURCE_DIRECTORY | audit --json SOURCE_DIRECTORY");
        System.exit(2);
    }
}
