import com.sun.source.tree.ImportTree;
import com.sun.source.tree.CompilationUnitTree;
import com.sun.source.util.SourcePositions;
import com.sun.source.util.JavacTask;
import com.sun.source.util.Trees;
import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.nio.file.FileVisitResult;
import java.nio.file.Files;
import java.nio.file.Path;
import java.nio.file.SimpleFileVisitor;
import java.nio.file.attribute.BasicFileAttributes;
import java.util.ArrayList;
import java.util.Comparator;
import java.util.List;
import java.util.Set;
import javax.tools.Diagnostic;
import javax.tools.DiagnosticCollector;
import javax.tools.JavaFileObject;
import javax.tools.ToolProvider;

/** Source-launchable Java frontend. Parsing imports does not require a project classpath. */
public final class OverTruss {
    static final String CODE = "java.hygiene.internal-jdk-imports";
    record Finding(String file, long line, String message) {}
    record Scan(String code, int files, List<Finding> findings, List<String> errors, String scope) {
        Scan(String code, int files, List<Finding> findings, List<String> errors) {
            this(code, files, findings, errors, "");
        }
        int printCheck() {
            if (files == 0 && errors.isEmpty()) {
                System.err.println(code + ": no matching sources");
                return 2;
            }
            for (var f : findings) System.out.printf("%s:%d %s %s%n", f.file(), f.line(), code, f.message());
            errors.forEach(System.err::println);
            System.out.printf("%s: %d %s in %d files checked%n", code, findings.size(),
                    code.endsWith(".internal-jdk-imports") ? "restricted imports" : "findings", files);
            return !errors.isEmpty() ? 2 : findings.isEmpty() ? 0 : 1;
        }
    }

    static boolean restricted(String name) {
        return name.startsWith("jdk.internal.") || name.equals("sun.misc.Unsafe") || name.startsWith("sun.misc.Unsafe.");
    }
    private static final Set<String> SKIP = Set.of(".git", ".gradle", ".idea", "build", "out", "target", "node_modules");

    public static void main(String[] args) {
        if (args.length == 1 && args[0].equals("list")) {
            System.out.println(CODE);
            return;
        }
        if (args.length != 3 || !args[0].equals("check") || !args[1].equals(CODE)) {
            System.err.println("Usage: java OverTruss.java list | check " + CODE + " SOURCE_DIRECTORY");
            System.exit(2);
        }
        try {
            Path root = Path.of(args[2]).toAbsolutePath().normalize();
            System.exit(scanJava(root, sources(root, Set.of(".java"))).printCheck());
        } catch (IOException | IllegalArgumentException e) {
            System.err.println(e.getMessage());
            System.exit(2);
        }
    }

    static List<Path> sources(Path root, Set<String> extensions) throws IOException {
        if (!Files.isDirectory(root)) throw new IOException("Expected source directory: " + root);
        List<Path> files = new ArrayList<>();
        Files.walkFileTree(root, new SimpleFileVisitor<Path>() {
            @Override public FileVisitResult preVisitDirectory(Path dir, BasicFileAttributes attrs) {
                return !dir.equals(root) && SKIP.contains(dir.getFileName().toString())
                        ? FileVisitResult.SKIP_SUBTREE : FileVisitResult.CONTINUE;
            }
            @Override public FileVisitResult visitFile(Path file, BasicFileAttributes attrs) {
                if (attrs.isRegularFile() && extensions.stream().anyMatch(file.toString()::endsWith)) files.add(file);
                return FileVisitResult.CONTINUE;
            }
        });
        files.sort(Comparator.naturalOrder());
        return files;
    }

    static Scan scanJava(Path root, List<Path> files) throws IOException {
        var findings = new ArrayList<Finding>();
        var errors = parse(files, (unit, positions) -> imports(root, unit, positions, findings));
        return new Scan(CODE, files.size(), findings, errors);
    }

    interface UnitVisitor {
        void visit(CompilationUnitTree unit, SourcePositions positions) throws IOException;
    }

    static List<String> parse(List<Path> files, UnitVisitor visitor) throws IOException {
        if (files.isEmpty()) return List.of();
        var compiler = ToolProvider.getSystemJavaCompiler();
        var errors = new DiagnosticCollector<JavaFileObject>();
        try (var manager = compiler.getStandardFileManager(errors, null, StandardCharsets.UTF_8)) {
            var task = (JavacTask) compiler.getTask(null, manager, errors, List.of("-proc:none"), null,
                    manager.getJavaFileObjectsFromPaths(files));
            var positions = Trees.instance(task).getSourcePositions();
            for (var unit : task.parse()) {
                visitor.visit(unit, positions);
            }
        }
        List<String> messages = new ArrayList<>();
        for (var diagnostic : errors.getDiagnostics()) {
            if (diagnostic.getKind() == Diagnostic.Kind.ERROR) {
                messages.add(diagnostic.toString());
            }
        }
        return messages;
    }

    static void imports(Path root, CompilationUnitTree unit, SourcePositions positions, List<Finding> findings) {
        for (ImportTree declaration : unit.getImports()) {
            String name = declaration.getQualifiedIdentifier().toString();
            if (restricted(name)) {
                long line = unit.getLineMap().getLineNumber(positions.getStartPosition(unit, declaration));
                Path file = root.relativize(Path.of(unit.getSourceFile().toUri()));
                findings.add(new Finding(file.toString(), line, name));
            }
        }
    }
}
