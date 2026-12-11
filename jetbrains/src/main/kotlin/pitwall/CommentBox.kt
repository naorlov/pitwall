package pitwall

import com.intellij.codeInsight.hint.HintManager
import com.intellij.openapi.actionSystem.DataContext
import com.intellij.openapi.application.ApplicationManager
import com.intellij.openapi.components.service
import com.intellij.openapi.editor.Editor
import com.intellij.openapi.editor.ScrollType
import com.intellij.openapi.editor.VisualPosition
import com.intellij.openapi.ui.ComboBox
import com.intellij.openapi.ui.popup.JBPopup
import com.intellij.openapi.ui.popup.JBPopupFactory
import com.intellij.openapi.ui.popup.JBPopupListener
import com.intellij.openapi.ui.popup.LightweightWindowEvent
import com.intellij.ui.SimpleListCellRenderer
import com.intellij.ui.awt.RelativePoint
import com.intellij.ui.components.JBLabel
import com.intellij.ui.components.JBScrollPane
import com.intellij.ui.components.JBTextArea
import com.intellij.util.ui.JBUI
import com.intellij.util.ui.UIUtil
import java.awt.BorderLayout
import java.awt.event.ActionEvent
import java.awt.event.InputEvent
import java.awt.event.KeyEvent
import javax.swing.AbstractAction
import javax.swing.JPanel
import javax.swing.KeyStroke
import javax.swing.text.DefaultEditorKit

/** The comments being written, by file and line, kept when the box closes unsent until the IDE does. */
private val drafts = mutableMapOf<String, String>()

/**
 * Opens the box a comment on the editor's selected lines is typed in, under them, starting with typed:
 * Enter sends it with `pitwall queue`, Shift+Enter starts a new line, Esc closes it and keeps the draft.
 */
fun openCommentBox(editor: Editor, dataContext: DataContext?, typed: String) {
    val project = editor.project ?: return
    val target = commentTarget(editor, dataContext) ?: return
    val draftKey = "${target.file}:${target.first}"
    val choice = project.service<SessionChoice>()

    val area = JBTextArea(drafts[draftKey].orEmpty() + typed, 3, 60).apply { lineWrap = true; wrapStyleWord = true }
    val sessionLabel = JBLabel().apply { foreground = UIUtil.getContextHelpForeground() }
    val sessionPicker = ComboBox<Session>().apply {
        renderer = SimpleListCellRenderer.create("") { it.name }
        addActionListener { (selectedItem as? Session)?.let { choice.pickedId = it.id } }
    }
    val errorLabel = JBLabel().apply { foreground = JBUI.CurrentTheme.Focus.errorColor(true); isVisible = false }
    val north = JPanel(BorderLayout()).apply { add(sessionLabel, BorderLayout.NORTH); add(sessionPicker, BorderLayout.SOUTH) }
    val south = JPanel(BorderLayout()).apply {
        add(errorLabel, BorderLayout.NORTH)
        add(JBLabel("⏎ send · ⇧⏎ new line · Esc closes").apply { foreground = UIUtil.getContextHelpForeground() }, BorderLayout.SOUTH)
    }
    val panel = JPanel(BorderLayout(0, JBUI.scale(4))).apply {
        border = JBUI.Borders.empty(6)
        add(north, BorderLayout.NORTH)
        add(JBScrollPane(area), BorderLayout.CENTER)
        add(south, BorderLayout.SOUTH)
    }

    fun showSessions() {
        val live = choice.live
        sessionPicker.isVisible = live != null && live.size > 1
        sessionLabel.text = when {
            live == null -> "Looking for the sessions in ${project.basePath}…"
            live.isEmpty() -> "No live session in ${project.basePath}: a plan or an artifact still takes comments"
            live.size == 1 -> "To ${live[0].name}"
            else -> "To:"
        }
        if (live != null && live.size > 1) {
            sessionPicker.removeAllItems()
            live.forEach(sessionPicker::addItem)
            sessionPicker.selectedItem = choice.target
        }
        panel.revalidate()
    }
    showSessions()

    var sent = false
    lateinit var popup: JBPopup
    fun send() {
        val comment = area.text.trim()
        if (comment.isEmpty()) return
        val live = choice.live.orEmpty()
        val session = if (live.size > 1) sessionPicker.selectedItem as? Session else choice.target
        area.isEnabled = false
        ApplicationManager.getApplication().executeOnPooledThread {
            val result = runPitwall(listOf("queue") + target.queueArguments(session?.id), project.basePath, comment)
            ApplicationManager.getApplication().invokeLater {
                area.isEnabled = true
                if (result.exitCode == 0) {
                    sent = true
                    drafts.remove(draftKey)
                    popup.closeOk(null)
                    HintManager.getInstance().showInformationHint(editor, "Queued for ${session?.name ?: "Claude"}")
                } else {
                    errorLabel.text = result.error.trim().removePrefix("pitwall queue: ").ifEmpty { "pitwall queue failed" }
                    errorLabel.isVisible = true
                    popup.pack(true, true)
                    area.requestFocusInWindow()
                }
            }
        }
    }
    area.inputMap.put(KeyStroke.getKeyStroke(KeyEvent.VK_ENTER, 0), "pitwall.send")
    area.actionMap.put("pitwall.send", object : AbstractAction() {
        override fun actionPerformed(e: ActionEvent) = send()
    })
    area.inputMap.put(KeyStroke.getKeyStroke(KeyEvent.VK_ENTER, InputEvent.SHIFT_DOWN_MASK), DefaultEditorKit.insertBreakAction)

    popup = JBPopupFactory.getInstance().createComponentPopupBuilder(panel, area)
        .setTitle("Comment on ${target.label(project.basePath)}")
        .setRequestFocus(true)
        .setFocusable(true)
        .setMovable(true)
        .setResizable(true)
        .setCancelOnClickOutside(true)
        .setCancelKeyEnabled(true)
        .addListener(object : JBPopupListener {
            override fun onClosed(event: LightweightWindowEvent) {
                if (!sent && area.text.isNotBlank()) drafts[draftKey] = area.text else if (!sent) drafts.remove(draftKey)
            }
        })
        .createPopup()
    choice.refresh {
        if (!popup.isDisposed) {
            showSessions()
            popup.pack(true, true)
        }
    }
    val lastLine = editor.offsetToVisualPosition(editor.document.getLineEndOffset(selectedLines(editor).last)).line
    editor.scrollingModel.scrollToCaret(ScrollType.MAKE_VISIBLE)
    popup.show(RelativePoint(editor.contentComponent, editor.visualPositionToXY(VisualPosition(lastLine + 1, 0))))
    area.caretPosition = area.text.length
}
