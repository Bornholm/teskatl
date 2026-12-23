package org.teskatl.app

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test
import org.teskatl.app.conversation.commonIndent
import org.teskatl.app.conversation.editArguments
import org.teskatl.app.conversation.textDiff
import org.teskatl.app.markdown.Diff
import org.teskatl.app.markdown.DiffKind

class EditDiffTest {
    private fun Diff.show() = lines.map {
        when (it.kind) {
            DiffKind.ADDED -> "+"
            DiffKind.REMOVED -> "-"
            else -> " "
        } + it.text
    }

    @Test
    fun linesAreCompared() {
        assertEquals(listOf(" a", "-b", "+B", " c", "+d", " e"), textDiff("a\nb\nc\ne", "a\nB\nc\nd\ne").show())
        assertEquals(listOf("+a"), textDiff("", "a").show())
        assertEquals(listOf("-a"), textDiff("a", "").show())
        assertEquals(listOf(" a", " a", "+a"), textDiff("a\na", "a\na\na").show())
        // Un saut de ligne final ajouté se voit.
        assertEquals(listOf(" a", "+"), textDiff("a", "a\n").show())
        // Des deux côtés, il ne fait pas de ligne.
        assertEquals(listOf(" a", "+b"), textDiff("a\n", "a\nb\n").show())
        assertEquals(listOf("-a"), textDiff("a\n", "").show())
        assertEquals(listOf(" a", "-"), textDiff("a\n\n", "a\n").show())
    }

    private fun assertRebuilt(old: String, new: String) {
        // Sauts de ligne finaux des deux côtés : ils ne font pas de ligne.
        val end = if (old.endsWith("\n") && new.endsWith("\n")) "\n" else ""
        val d = textDiff(old, new).lines
        assertEquals(old, d.filter { it.kind != DiffKind.ADDED }.joinToString("\n") { it.text } + end)
        assertEquals(new, d.filter { it.kind != DiffKind.REMOVED }.joinToString("\n") { it.text } + end)
    }

    // Quel que soit le chemin suivi, le diff rend les deux textes.
    @Test
    fun bothTextsCanBeRebuilt() {
        val r = java.util.Random(7)
        repeat(300) {
            fun text() = List(1 + r.nextInt(12)) { "abc"[r.nextInt(3)].toString() }.joinToString("\n") + if (r.nextBoolean()) "\n" else ""
            assertRebuilt(text(), text())
        }
        // Trop grand pour une comparaison fine.
        val old = List(1500) { "x$it" }.joinToString("\n")
        val new = List(1500) { "y$it" }.joinToString("\n")
        assertEquals(3000, textDiff(old, new).lines.size)
        assertRebuilt("debut\n$old\nfin", "debut\n$new\nfin")
        assertRebuilt(old, "x")
    }

    @Test
    fun editsAreRecognized() {
        val e = editArguments(listOf("path" to "a.go", "edits" to """[{"oldText":"a\nb","newText":"a"},{"newText":"y","oldText":"x"}]"""))!!
        assertEquals(listOf(listOf(" a", "-b"), listOf("-x", "+y")), e.diffs.map { it.show() })
        assertEquals(listOf("path" to "a.go"), e.others)
        val single = editArguments(listOf("file_path" to "a.go", "old_string" to "x", "new_string" to "y", "replace_all" to "true"))!!
        assertEquals(listOf("file_path" to "a.go", "replace_all" to "true"), single.others)
    }

    // Une forme inconnue reste brute : rien n'est caché.
    @Test
    fun unknownShapesStayRaw() {
        for (edits in listOf("", "[]", "{}", "[1]", "pas du JSON", """[{"oldText":"a"}]""", """[{"oldText":"a","newText":3}]""",
            """[{"oldText":"a","newText":"b","all":true}]""", """[{"oldText":"a","newText":"b"},{"x":"y"}]""")) {
            assertNull(edits, editArguments(listOf("path" to "a", "edits" to edits)))
        }
        assertNull(editArguments(listOf("command" to "ls")))
        assertNull(editArguments(listOf("oldText" to "a")))
    }

    @Test
    fun commonIndentIsFound() {
        assertEquals("\t\t", textDiff("\t\ta\n\n\t\t\tb", "\t\ta").commonIndent())
        assertEquals("", textDiff("\ta", "    a").commonIndent())
        assertEquals("", textDiff("", "").commonIndent())
    }
}
