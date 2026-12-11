package pitwall

import org.junit.Assert.assertEquals
import org.junit.Test

class CommentTargetTest {
    @Test
    fun `a comment on lines of a file is queued with the session, the lines and the first line's text`() {
        val target = CommentTarget("/repo/a.go", 3, 5, "\tsay(\"hi\")")
        assertEquals(listOf("--session", "s1", "--line-text", "\tsay(\"hi\")", "/repo/a.go:3-5"), target.queueArguments("s1"))
        assertEquals(listOf("--line-text", "x", "/repo/a.go:3"), CommentTarget("/repo/a.go", 3, 3, "x").queueArguments(null))
    }

    @Test
    fun `a comment on a diff's old side names it, and the revisions compared`() {
        val target = CommentTarget("/repo/a.go", 7, 7, "gone", old = true, rangeName = "a1b2c3d4..working-copy")
        assertEquals(listOf("--old", "--range", "a1b2c3d4..working-copy", "--line-text", "gone", "/repo/a.go:7"), target.queueArguments(null))
        assertEquals("a.go:7 (old)", target.label("/repo"))
    }

    @Test
    fun `the box names the lines from the project's directory, else from home`() {
        val home = System.getProperty("user.home")
        assertEquals("internal/a.go:3-4", CommentTarget("/repo/internal/a.go", 3, 4, "").label("/repo"))
        assertEquals("~/notes/b.md:1", CommentTarget("$home/notes/b.md", 1, 1, "").label("/repo"))
        assertEquals("/etc/hosts:2", CommentTarget("/etc/hosts", 2, 2, "").label(null))
    }

    @Test
    fun `a commit hash is cut to 8 characters, any other revision kept whole`() {
        assertEquals("27a2d327", shortRevision("27a2d327ab9c71e2f1d7c8e3b44c1b0a9b8c7d6e"))
        assertEquals("main", shortRevision("main"))
        assertEquals("1234", shortRevision("1234"))
    }

    @Test
    fun `the live sessions are read from pitwall sessions' tab-separated lines`() {
        val output = "id-1\tclaude\t2026-12-11T21:47:39+04:00\t5/7\t1\tlive\tTitle one\tGoal one\n" +
            "id-2\tclaude\t2026-12-11T14:41:34+04:00\t12/12\t0\t\tTitle two\t\n" +
            "id-3\tkimi\t2026-12-10T10:00:00+04:00\t0/0\t0\tlive\t\t\n"
        assertEquals(
            listOf(Session("id-1", true, "Title one", "Goal one"), Session("id-2", false, "Title two", ""), Session("id-3", true, "", "")),
            parseSessions(output),
        )
        assertEquals(listOf("Goal one", "Title two", "id-3"), parseSessions(output).map { it.name })
    }
}
