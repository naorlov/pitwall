package pitwall

import com.intellij.openapi.actionSystem.IdeActions
import com.intellij.openapi.editor.ex.EditorEx
import com.intellij.openapi.ui.popup.JBPopup
import com.intellij.testFramework.PlatformTestUtil
import com.intellij.testFramework.fixtures.BasePlatformTestCase
import com.intellij.testFramework.fixtures.impl.TempDirTestFixtureImpl
import com.intellij.ui.UiInterceptors
import com.intellij.ui.components.JBTextArea
import com.intellij.util.ui.UIUtil
import java.awt.event.ActionEvent
import java.nio.file.Files

class CommentModeTest : BasePlatformTestCase() {
    // On disk, as a file the plugin comments on is.
    override fun createTempDirTestFixture() = TempDirTestFixtureImpl()

    override fun tearDown() {
        try {
            if (CommentMode.getInstance().isOn) CommentMode.getInstance().toggle()
            UiInterceptors.clear()
            System.clearProperty("pitwall.binary")
        } finally {
            super.tearDown()
        }
    }

    private fun interceptBox(): () -> JBPopup? {
        var box: JBPopup? = null
        UiInterceptors.register(object : UiInterceptors.UiInterceptor<JBPopup>(JBPopup::class.java) {
            override fun doIntercept(component: JBPopup) {
                box = component
            }
        })
        return { box }
    }

    private fun JBPopup.textArea(): JBTextArea = UIUtil.findComponentOfType(content, JBTextArea::class.java)!!

    fun `test in comment mode the file is read-only and typing opens the box on the caret's line with the character typed`() {
        myFixture.configureByText("a.py", "one\ntw<caret>o\nthree\n")
        CommentMode.getInstance().toggle()
        assertTrue((myFixture.editor as EditorEx).isViewer)
        val box = interceptBox()
        myFixture.type('w')
        assertEquals("one\ntwo\nthree\n", myFixture.editor.document.text)
        assertEquals("w", box()!!.textArea().text)
        assertEquals(CommentTarget(myFixture.file.virtualFile.path, 2, 2, "two"), commentTarget(myFixture.editor, null))
    }

    fun `test the lines selected are the lines commented on`() {
        myFixture.configureByText("a.py", "<selection>one\ntwo\n</selection>three\n")
        assertEquals(CommentTarget(myFixture.file.virtualFile.path, 1, 2, "one"), commentTarget(myFixture.editor, null))
    }

    fun `test Esc turns comment mode off and the file takes typing again`() {
        myFixture.configureByText("a.py", "one\n<caret>two\n")
        CommentMode.getInstance().toggle()
        myFixture.performEditorAction(IdeActions.ACTION_EDITOR_ESCAPE)
        assertFalse(CommentMode.getInstance().isOn)
        assertFalse((myFixture.editor as EditorEx).isViewer)
        myFixture.type('x')
        assertEquals("one\nxtwo\n", myFixture.editor.document.text)
    }

    fun `test Enter in the box sends the comment with pitwall queue and closes it`() {
        val dir = Files.createTempDirectory("pitwall-test")
        val record = dir.resolve("record")
        val fake = dir.resolve("pitwall")
        Files.writeString(fake, "#!/bin/sh\n[ \"$1\" = queue ] || exit 0\n{ printf '%s\\n' \"$@\"; cat; } > $record.part && mv $record.part $record\n")
        fake.toFile().setExecutable(true)
        System.setProperty("pitwall.binary", fake.toString())
        myFixture.configureByText("a.py", "one\n<caret>two\n")
        val box = interceptBox()
        myFixture.performEditorAction("pitwall.CommentForClaude")
        val area = box()!!.textArea()
        area.text = "why two?"
        area.actionMap.get("pitwall.send").actionPerformed(ActionEvent(area, ActionEvent.ACTION_PERFORMED, ""))
        val deadline = System.currentTimeMillis() + 10_000
        while (!(Files.exists(record) && box()!!.isDisposed) && System.currentTimeMillis() < deadline) {
            PlatformTestUtil.dispatchAllInvocationEventsInIdeEventQueue()
            Thread.sleep(20)
        }
        assertEquals(listOf("queue", "--line-text", "two", myFixture.file.virtualFile.path + ":2", "why two?"), Files.readAllLines(record))
        assertTrue(box()!!.isDisposed)
    }
}
