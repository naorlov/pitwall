package pitwall

import com.intellij.openapi.actionSystem.ActionUpdateThread
import com.intellij.openapi.actionSystem.AnAction
import com.intellij.openapi.actionSystem.AnActionEvent
import com.intellij.openapi.actionSystem.CommonDataKeys
import com.intellij.openapi.actionSystem.DataContext
import com.intellij.openapi.actionSystem.ToggleAction
import com.intellij.openapi.editor.Caret
import com.intellij.openapi.editor.Editor
import com.intellij.openapi.editor.actionSystem.ActionPlan
import com.intellij.openapi.editor.actionSystem.EditorActionHandler
import com.intellij.openapi.editor.actionSystem.TypedActionHandler
import com.intellij.openapi.editor.actionSystem.TypedActionHandlerEx
import com.intellij.openapi.project.DumbAware

/** Ctrl+Shift+X: comment mode on in every editor, or off. */
class ToggleCommentModeAction : ToggleAction(), DumbAware {
    override fun isSelected(e: AnActionEvent): Boolean = CommentMode.getInstance().isOn

    override fun setSelected(e: AnActionEvent, state: Boolean) {
        if (state != CommentMode.getInstance().isOn) CommentMode.getInstance().toggle()
    }

    override fun getActionUpdateThread() = ActionUpdateThread.BGT
}

/** "Comment for Claude" in the editor's right-click menu: the box for one comment, out of comment mode. */
class CommentForClaudeAction : AnAction(), DumbAware {
    override fun actionPerformed(e: AnActionEvent) {
        val editor = e.getData(CommonDataKeys.EDITOR) ?: return
        openCommentBox(editor, e.dataContext, "")
    }

    override fun update(e: AnActionEvent) {
        e.presentation.isEnabledAndVisible = e.getData(CommonDataKeys.EDITOR)?.project != null
    }

    override fun getActionUpdateThread() = ActionUpdateThread.BGT
}

/** In comment mode, a character typed in an editor opens the comment box with it, rather than going in the file. */
class CommentModeTypedHandler(private val original: TypedActionHandler) : TypedActionHandlerEx {
    override fun beforeExecute(editor: Editor, c: Char, context: DataContext, plan: ActionPlan) {
        if (!CommentMode.getInstance().isActiveIn(editor)) (original as? TypedActionHandlerEx)?.beforeExecute(editor, c, context, plan)
    }

    override fun execute(editor: Editor, charTyped: Char, dataContext: DataContext) {
        if (CommentMode.getInstance().isActiveIn(editor)) openCommentBox(editor, dataContext, charTyped.toString())
        else original.execute(editor, charTyped, dataContext)
    }
}

/** In comment mode, Esc in an editor turns it off, once no lines are selected. */
class CommentModeEscapeHandler(private val original: EditorActionHandler) : EditorActionHandler() {
    override fun doExecute(editor: Editor, caret: Caret?, dataContext: DataContext?) {
        if (CommentMode.getInstance().isActiveIn(editor) && !editor.selectionModel.hasSelection()) CommentMode.getInstance().toggle()
        else original.execute(editor, caret, dataContext)
    }

    override fun isEnabledForCaret(editor: Editor, caret: Caret, dataContext: DataContext?): Boolean =
        CommentMode.getInstance().isActiveIn(editor) || original.isEnabled(editor, caret, dataContext)
}
