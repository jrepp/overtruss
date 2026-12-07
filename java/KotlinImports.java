import java.io.IOException;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.ArrayList;
import java.util.List;
import org.jetbrains.kotlin.cli.jvm.compiler.EnvironmentConfigFiles;
import org.jetbrains.kotlin.cli.jvm.compiler.KotlinCoreEnvironment;
import org.jetbrains.kotlin.com.intellij.openapi.util.Disposer;
import org.jetbrains.kotlin.com.intellij.psi.PsiErrorElement;
import org.jetbrains.kotlin.com.intellij.psi.util.PsiTreeUtil;
import org.jetbrains.kotlin.config.CompilerConfiguration;
import org.jetbrains.kotlin.psi.KtPsiFactory;

final class KotlinImports {
    static final String CODE = "kotlin.hygiene.internal-jdk-imports";

    static OverTruss.Scan scan(Path root, List<Path> files) throws IOException {
        if (files.isEmpty()) return new OverTruss.Scan(CODE, 0, List.of(), List.of());
        var findings = new ArrayList<OverTruss.Finding>();
        var errors = new ArrayList<String>();
        var lifetime = Disposer.newDisposable();
        try {
            var env = KotlinCoreEnvironment.createForProduction(lifetime, new CompilerConfiguration(),
                    EnvironmentConfigFiles.JVM_CONFIG_FILES);
            var parser = new KtPsiFactory(env.getProject(), false);
            for (var path : files) {
                String file = root.relativize(path).toString();
                String text = Files.readString(path).replace("\r\n", "\n").replace('\r', '\n');
                var unit = parser.createFile(path.getFileName().toString(), text);
                var document = unit.getViewProvider().getDocument();
                for (var error : PsiTreeUtil.findChildrenOfType(unit, PsiErrorElement.class)) {
                    errors.add(file + ":" + (document.getLineNumber(error.getTextOffset()) + 1) + " " + error.getErrorDescription());
                }
                for (var directive : unit.getImportDirectives()) {
                    var target = directive.getImportedFqName();
                    if (target == null) continue;
                    String name = target.asString() + (directive.isAllUnder() ? ".*" : "");
                    if (OverTruss.restricted(name)) findings.add(new OverTruss.Finding(file,
                            document.getLineNumber(directive.getTextOffset()) + 1, name));
                }
            }
        } finally {
            Disposer.dispose(lifetime);
        }
        return new OverTruss.Scan(CODE, files.size(), findings, errors);
    }
}
