package pitwall

import com.intellij.execution.configurations.GeneralCommandLine
import com.intellij.execution.process.CapturingProcessHandler
import java.nio.file.Path

/**
 * The pitwall every machine has, as an IDE started from the Dock has no shell PATH to find it by; the
 * system property pitwall.binary names another, as a test's.
 */
private val pitwallBinary: Path
    get() = System.getProperty("pitwall.binary")?.let(Path::of) ?: Path.of(System.getProperty("user.home"), ".claude", "bin", "pitwall")

/** A session `pitwall sessions` lists. */
data class Session(val id: String, val live: Boolean, val title: String, val goal: String) {
    val name: String get() = goal.ifBlank { title }.ifBlank { id }
}

/** The sessions in `pitwall sessions`'s output, a tab-separated line each. */
fun parseSessions(output: String): List<Session> = output.lines().mapNotNull { line ->
    val fields = line.split('\t')
    if (fields.size < 8) null else Session(fields[0], fields[5] == "live", fields[6], fields[7])
}

class PitwallResult(val exitCode: Int, val output: String, val error: String)

/** Runs pitwall with the arguments in dir, input on its stdin; it blocks, so not on the EDT. */
fun runPitwall(arguments: List<String>, dir: String?, input: String = ""): PitwallResult {
    val command = GeneralCommandLine(listOf(pitwallBinary.toString()) + arguments).withWorkingDirectory(dir?.let(Path::of))
    val handler = try {
        CapturingProcessHandler(command)
    } catch (e: Exception) {
        return PitwallResult(-1, "", "can't run $pitwallBinary: ${e.message}")
    }
    handler.processInput.use { it.write(input.toByteArray()) }
    val output = handler.runProcess(30_000)
    return PitwallResult(output.exitCode, output.stdout, output.stderr)
}

/** The sessions live in dir, as pitwall lists them; it blocks, so not on the EDT. */
fun liveSessions(dir: String): List<Session> = parseSessions(runPitwall(listOf("sessions"), dir).output).filter { it.live }
