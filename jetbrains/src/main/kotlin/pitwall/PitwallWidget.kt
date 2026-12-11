package pitwall

import com.intellij.openapi.components.service
import com.intellij.openapi.project.Project
import com.intellij.openapi.ui.popup.JBPopupFactory
import com.intellij.openapi.ui.popup.PopupStep
import com.intellij.openapi.ui.popup.util.BaseListPopupStep
import com.intellij.openapi.wm.StatusBar
import com.intellij.openapi.wm.StatusBarWidget
import com.intellij.openapi.wm.StatusBarWidgetFactory
import com.intellij.ui.awt.RelativePoint
import com.intellij.util.Consumer
import java.awt.Component
import java.awt.event.MouseEvent

class PitwallWidgetFactory : StatusBarWidgetFactory {
    override fun getId() = PitwallWidget.ID
    override fun getDisplayName() = "pitwall"
    override fun createWidget(project: Project): StatusBarWidget = PitwallWidget(project)
}

/** The status bar entry: the session comments go to, whether comment mode is on, and a click to pick another. */
class PitwallWidget(private val project: Project) : StatusBarWidget, StatusBarWidget.TextPresentation {
    private var statusBar: StatusBar? = null

    override fun ID() = ID

    override fun install(statusBar: StatusBar) {
        this.statusBar = statusBar
        project.service<SessionChoice>().refresh()
    }

    override fun getPresentation() = this

    override fun getText(): String {
        val choice = project.service<SessionChoice>()
        val session = choice.target?.name?.let { if (it.length > 40) it.take(39) + "…" else it }
        val to = when {
            session != null -> session
            choice.live.isNullOrEmpty() -> "no live session"
            else -> "pick a session"
        }
        return if (CommentMode.getInstance().isOn) "Comment mode · $to" else "pitwall: $to"
    }

    override fun getAlignment() = Component.LEFT_ALIGNMENT

    override fun getTooltipText() = "Where comments go: click to pick the session. Ctrl+Shift+X turns comment mode on and off."

    override fun getClickConsumer(): Consumer<MouseEvent> = Consumer { event ->
        val choice = project.service<SessionChoice>()
        choice.refresh {
            val live = choice.live.orEmpty()
            if (live.isEmpty()) return@refresh
            val step = object : BaseListPopupStep<Session>("Comments go to", live) {
                override fun getTextFor(value: Session) = value.name

                override fun onChosen(selectedValue: Session, finalChoice: Boolean): PopupStep<*>? {
                    choice.pickedId = selectedValue.id
                    statusBar?.updateWidget(ID)
                    return FINAL_CHOICE
                }
            }
            JBPopupFactory.getInstance().createListPopup(step).show(RelativePoint(event))
        }
    }

    override fun dispose() {
        statusBar = null
    }

    companion object {
        const val ID = "pitwall"
    }
}
