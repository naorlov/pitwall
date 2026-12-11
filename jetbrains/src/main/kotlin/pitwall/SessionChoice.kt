package pitwall

import com.intellij.openapi.application.ApplicationManager
import com.intellij.openapi.components.Service
import com.intellij.openapi.project.Project
import com.intellij.openapi.wm.WindowManager

/** The live sessions of the project's directory, and the one its comments go to. */
@Service(Service.Level.PROJECT)
class SessionChoice(private val project: Project) {
    @Volatile
    var live: List<Session>? = null
        private set

    /** The session picked from several; kept until it ends. */
    @Volatile
    var pickedId: String? = null

    /** The session comments go to: the one picked, or the only one live. */
    val target: Session?
        get() = live?.let { sessions -> sessions.firstOrNull { it.id == pickedId } ?: sessions.singleOrNull() }

    /** Lists the live sessions again, in the background, then calls done on the EDT. */
    fun refresh(done: () -> Unit = {}) {
        val dir = project.basePath ?: return
        ApplicationManager.getApplication().executeOnPooledThread {
            val sessions = liveSessions(dir)
            ApplicationManager.getApplication().invokeLater({
                live = sessions
                if (sessions.none { it.id == pickedId }) pickedId = null
                WindowManager.getInstance().getStatusBar(project)?.updateWidget(PitwallWidget.ID)
                done()
            }, project.disposed)
        }
    }
}
