package pitwall

import com.intellij.openapi.Disposable
import com.intellij.openapi.application.ApplicationManager
import com.intellij.openapi.components.Service
import com.intellij.openapi.components.service
import com.intellij.openapi.editor.Editor
import com.intellij.openapi.editor.EditorFactory
import com.intellij.openapi.editor.EditorKind
import com.intellij.openapi.editor.colors.EditorColors
import com.intellij.openapi.editor.event.CaretEvent
import com.intellij.openapi.editor.event.CaretListener
import com.intellij.openapi.editor.event.EditorFactoryEvent
import com.intellij.openapi.editor.event.EditorFactoryListener
import com.intellij.openapi.editor.event.SelectionEvent
import com.intellij.openapi.editor.event.SelectionListener
import com.intellij.openapi.editor.ex.EditorEx
import com.intellij.openapi.editor.markup.HighlighterLayer
import com.intellij.openapi.editor.markup.RangeHighlighter
import com.intellij.openapi.editor.markup.TextAttributes
import com.intellij.openapi.fileEditor.FileDocumentManager
import com.intellij.openapi.project.ProjectManager
import java.util.WeakHashMap

/**
 * Comment mode, in every editor of the IDE at once while it is on, as the pane's select mode: the
 * caret's line, or the lines selected, is highlighted, the file is read-only, and typing opens the
 * comment box on those lines.
 */
@Service(Service.Level.APP)
class CommentMode : Disposable {
    var isOn = false
        private set

    /** Each editor in comment mode, and whether it was read-only before. */
    private val readOnlyBefore = WeakHashMap<Editor, Boolean>()
    private val highlighters = WeakHashMap<Editor, List<RangeHighlighter>>()

    init {
        val editors = EditorFactory.getInstance()
        editors.eventMulticaster.addCaretListener(object : CaretListener {
            override fun caretPositionChanged(event: CaretEvent) = highlight(event.editor)
        }, this)
        editors.eventMulticaster.addSelectionListener(object : SelectionListener {
            override fun selectionChanged(event: SelectionEvent) = highlight(event.editor)
        }, this)
        editors.addEditorFactoryListener(object : EditorFactoryListener {
            override fun editorCreated(event: EditorFactoryEvent) {
                if (isOn) turnOnIn(event.editor)
            }
        }, this)
    }

    fun toggle() {
        isOn = !isOn
        for (editor in EditorFactory.getInstance().allEditors) {
            if (isOn) turnOnIn(editor) else turnOffIn(editor)
        }
        for (project in ProjectManager.getInstance().openProjects) {
            project.service<SessionChoice>().refresh()
        }
    }

    /** Whether typing in the editor comments on its lines. */
    fun isActiveIn(editor: Editor): Boolean = isOn && takesComments(editor)

    /** Whether the editor shows a diff, or a file on disk, which comments name. */
    private fun takesComments(editor: Editor) = editor.project != null && when (editor.editorKind) {
        EditorKind.DIFF -> true
        EditorKind.CONSOLE, EditorKind.PREVIEW -> false
        else -> FileDocumentManager.getInstance().getFile(editor.document)?.isInLocalFileSystem == true
    }

    private fun turnOnIn(editor: Editor) {
        if (!takesComments(editor) || editor !is EditorEx || editor in readOnlyBefore) return
        readOnlyBefore[editor] = editor.isViewer
        editor.isViewer = true
        highlight(editor)
    }

    private fun turnOffIn(editor: Editor) {
        readOnlyBefore.remove(editor)?.let { (editor as EditorEx).isViewer = it }
        highlighters.remove(editor)?.forEach { editor.markupModel.removeHighlighter(it) }
    }

    private fun highlight(editor: Editor) {
        if (editor !in readOnlyBefore) return
        highlighters.remove(editor)?.forEach { editor.markupModel.removeHighlighter(it) }
        val attributes = TextAttributes().apply { backgroundColor = editor.colorsScheme.getColor(EditorColors.SELECTION_BACKGROUND_COLOR) }
        highlighters[editor] = selectedLines(editor).map { line ->
            editor.markupModel.addLineHighlighter(line, HighlighterLayer.SELECTION - 1, attributes)
        }
    }

    override fun dispose() {
        if (isOn) ApplicationManager.getApplication().invokeLater { EditorFactory.getInstance().allEditors.forEach(::turnOffIn) }
    }

    companion object {
        fun getInstance(): CommentMode = service()
    }
}
