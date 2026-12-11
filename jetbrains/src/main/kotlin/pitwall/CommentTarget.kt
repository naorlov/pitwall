package pitwall

import com.intellij.diff.DiffVcsDataKeys
import com.intellij.diff.contents.DocumentContent
import com.intellij.diff.tools.fragmented.UnifiedDiffViewer
import com.intellij.diff.tools.util.DiffDataKeys
import com.intellij.diff.tools.util.side.TwosideTextDiffViewer
import com.intellij.diff.util.Side
import com.intellij.openapi.actionSystem.DataContext
import com.intellij.openapi.editor.Editor
import com.intellij.openapi.fileEditor.FileDocumentManager
import com.intellij.openapi.util.TextRange

/** The lines of a file a comment is on, as `pitwall queue` names them; lines count from 1. */
data class CommentTarget(
    val file: String,
    val first: Int,
    val last: Int,
    val firstLineText: String,
    /** Whether the lines are on a diff's old side. */
    val old: Boolean = false,
    /** The revisions the diff compares, base..source. */
    val rangeName: String? = null,
) {
    /** The lines as the comment box's title names them, the path from projectDir when inside it. */
    fun label(projectDir: String?): String {
        val path = when {
            projectDir != null && file.startsWith("$projectDir/") -> file.removePrefix("$projectDir/")
            file.startsWith(System.getProperty("user.home") + "/") -> "~" + file.removePrefix(System.getProperty("user.home"))
            else -> file
        }
        return path + ":" + (if (last > first) "$first-$last" else "$first") + (if (old) " (old)" else "")
    }

    fun queueArguments(sessionId: String?): List<String> = buildList {
        if (sessionId != null) addAll(listOf("--session", sessionId))
        if (old) add("--old")
        if (rangeName != null) addAll(listOf("--range", rangeName))
        addAll(listOf("--line-text", firstLineText))
        add("$file:" + if (last > first) "$first-$last" else "$first")
    }
}

/** The lines selected in the editor, or the caret's line, counted from 0. */
fun selectedLines(editor: Editor): IntRange {
    val document = editor.document
    val selection = editor.selectionModel
    if (!selection.hasSelection()) return editor.caretModel.logicalPosition.line.let { it..it }
    val first = document.getLineNumber(selection.selectionStart)
    var last = document.getLineNumber(selection.selectionEnd)
    // A selection of whole lines ends at the start of the next.
    if (last > first && selection.selectionEnd == document.getLineStartOffset(last)) last--
    return first..last
}

/** What a comment typed in the editor is on: its selected lines, of its file or of the diff it shows. */
fun commentTarget(editor: Editor, dataContext: DataContext?): CommentTarget? {
    val lines = selectedLines(editor)
    val document = editor.document
    val firstLineText = document.getText(TextRange(document.getLineStartOffset(lines.first), document.getLineEndOffset(lines.first)))
    when (val viewer = dataContext?.getData(DiffDataKeys.DIFF_VIEWER)) {
        is TwosideTextDiffViewer -> {
            val side = if (viewer.getEditor(Side.LEFT) == editor) Side.LEFT else Side.RIGHT
            return diffTarget(viewer.getContent(Side.LEFT), viewer.getContent(Side.RIGHT), side, lines.first + 1, lines.last + 1, firstLineText)
        }
        is UnifiedDiffViewer -> {
            val newFirst = viewer.transferLineFromOnesideStrict(Side.RIGHT, lines.first)
            val side = if (newFirst >= 0) Side.RIGHT else Side.LEFT
            val first = if (newFirst >= 0) newFirst else viewer.transferLineFromOnesideStrict(Side.LEFT, lines.first)
            val last = viewer.transferLineFromOnesideStrict(side, lines.last).takeIf { it >= first } ?: first
            if (first < 0) return null
            return diffTarget(viewer.getContent(Side.LEFT), viewer.getContent(Side.RIGHT), side, first + 1, last + 1, firstLineText)
        }
    }
    val file = FileDocumentManager.getInstance().getFile(document)?.takeIf { it.isInLocalFileSystem } ?: return null
    return CommentTarget(file.path, lines.first + 1, lines.last + 1, firstLineText)
}

private fun diffTarget(left: DocumentContent, right: DocumentContent, side: Side, first: Int, last: Int, firstLineText: String): CommentTarget? {
    val file = localPath(right) ?: revisionPath(right) ?: localPath(left) ?: revisionPath(left) ?: return null
    val base = revision(left)
    val source = revision(right) ?: if (localPath(right) != null) "working-copy" else null
    val rangeName = if (base != null && source != null) "$base..$source" else null
    return CommentTarget(file, first, last, firstLineText, side == Side.LEFT, rangeName)
}

private fun localPath(content: DocumentContent): String? = content.highlightFile?.takeIf { it.isInLocalFileSystem }?.path

private fun revisionPath(content: DocumentContent): String? = content.getUserData(DiffVcsDataKeys.REVISION_INFO)?.first?.path

private fun revision(content: DocumentContent): String? =
    content.getUserData(DiffVcsDataKeys.REVISION_INFO)?.second?.asString()?.let(::shortRevision)

/** A revision as a person names it: a commit hash cut to 8 characters, anything else whole. */
fun shortRevision(revision: String): String =
    if (revision.length > 12 && revision.all { it in '0'..'9' || it in 'a'..'f' }) revision.take(8) else revision
