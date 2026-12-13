import com.sun.source.tree.*;
import com.sun.source.util.TreePathScanner;
import java.io.IOException;
import java.nio.file.Path;
import java.util.*;
import javax.lang.model.element.Modifier;

final class JavaChecks {
    static final String SIZE = "java.architecture.file-size-limit";
    static final String PARAMS = "java.complexity.parameter-limit";
    static final String EMPTY = "java.errors.empty-catch";
    static final String STATE = "java.state.mutable-static-fields";
    static final String LOCK = "java.concurrency.string-literal-lock";
    static final String BOUNDARY = "java.architecture.forbidden-imports";
    static final String REQUEST_BODY = "java.contract.validated-request-body";
    static final List<String> SYNTAX = List.of(OverTruss.CODE, SIZE, PARAMS, EMPTY, STATE, LOCK, BOUNDARY, REQUEST_BODY);

    static List<OverTruss.Scan> scan(Path root, List<Path> files, JavaPolicy policy) throws IOException {
        Map<String, List<OverTruss.Finding>> findings = new LinkedHashMap<>();
        SYNTAX.forEach(code -> findings.put(code, new ArrayList<>()));
        var errors = OverTruss.parse(files, (unit, positions) -> {
            String file = root.relativize(Path.of(unit.getSourceFile().toUri())).toString();
            var lines = unit.getLineMap();
            long length = unit.getSourceFile().getCharContent(true).toString().lines().count();
            if (length > policy.fileLines()) findings.get(SIZE).add(new OverTruss.Finding(file, 1,
                    length + " lines (limit " + policy.fileLines() + ")"));
            OverTruss.imports(root, unit, positions, findings.get(OverTruss.CODE));
            String owner = unit.getPackageName() == null ? "" : unit.getPackageName().toString();
            for (var declaration : unit.getImports()) {
                String imported = declaration.getQualifiedIdentifier().toString();
                if (policy.boundaries().stream().anyMatch(rule -> rule.matches(owner, imported))) {
                    long line = lines.getLineNumber(positions.getStartPosition(unit, declaration));
                    findings.get(BOUNDARY).add(new OverTruss.Finding(file, line, owner + " imports " + imported));
                }
            }
            new TreePathScanner<Void, Void>() {
                void report(String code, Tree tree, String message) {
                    long start = positions.getStartPosition(unit, tree);
                    if (start >= 0) findings.get(code).add(new OverTruss.Finding(file, lines.getLineNumber(start), message));
                }
                @Override public Void visitMethod(MethodTree tree, Void unused) {
                    int n = tree.getParameters().size();
                    if (n > policy.parameters()) report(PARAMS, tree,
                            tree.getName() + " has " + n + " parameters (limit " + policy.parameters() + ")");
                    for (var param : tree.getParameters()) {
                        boolean hasRequestBody = false;
                        boolean hasValid = false;
                        for (var ann : param.getModifiers().getAnnotations()) {
                            String type = ann.getAnnotationType().toString();
                            String simple = type.contains(".") ? type.substring(type.lastIndexOf('.') + 1) : type;
                            if (simple.equals("RequestBody")) hasRequestBody = true;
                            if (simple.equals("Valid") || simple.equals("Validated")) hasValid = true;
                        }
                        if (hasRequestBody && !hasValid) {
                            report(REQUEST_BODY, param,
                                    "parameter " + param.getName() + " annotated with @RequestBody is missing @Valid or @Validated");
                        }
                    }
                    return super.visitMethod(tree, unused);
                }
                @Override public Void visitCatch(CatchTree tree, Void unused) {
                    if (tree.getBlock().getStatements().isEmpty()) report(EMPTY, tree, "empty catch block");
                    return super.visitCatch(tree, unused);
                }
                @Override public Void visitVariable(VariableTree tree, Void unused) {
                    var flags = tree.getModifiers().getFlags();
                    Tree owner = getCurrentPath().getParentPath().getLeaf();
                    if (owner instanceof ClassTree && owner.getKind() != Tree.Kind.INTERFACE &&
                            owner.getKind() != Tree.Kind.ANNOTATION_TYPE && flags.contains(Modifier.STATIC) &&
                            !flags.contains(Modifier.FINAL)) report(STATE, tree, "reassignable static field " + tree.getName());
                    return super.visitVariable(tree, unused);
                }
                @Override public Void visitSynchronized(SynchronizedTree tree, Void unused) {
                    ExpressionTree lock = tree.getExpression();
                    while (lock instanceof ParenthesizedTree p) lock = p.getExpression();
                    if (lock.getKind() == Tree.Kind.STRING_LITERAL) report(LOCK, tree, "synchronized on a string literal");
                    return super.visitSynchronized(tree, unused);
                }
            }.scan(unit, null);
        });
        return SYNTAX.stream().map(code -> new OverTruss.Scan(code, files.size(), findings.get(code), errors)).toList();
    }
}
