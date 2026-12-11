import org.jetbrains.intellij.platform.gradle.TestFrameworkType
import org.jetbrains.kotlin.gradle.dsl.JvmTarget
import org.jetbrains.kotlin.gradle.dsl.KotlinVersion

plugins {
    id("org.jetbrains.kotlin.jvm") version "2.5.0"
    id("org.jetbrains.intellij.platform") version "2.20.1"
}

group = "dev.naorlov.pitwall"
version = "0.1.0"

repositories {
    mavenCentral()
    intellijPlatform {
        defaultRepositories()
    }
}

dependencies {
    intellijPlatform {
        intellijIdea("2025.3")
        // DiffVcsDataKeys, which names the revisions a diff compares.
        bundledModule("intellij.platform.vcs.impl")
        testFramework(TestFrameworkType.Platform)
    }
    testImplementation("junit:junit:4.13.2")
}

kotlin {
    jvmToolchain(21)
    compilerOptions {
        jvmTarget = JvmTarget.JVM_21
        // The IDE brings its own Kotlin, 2.2.20 in 2025.3.
        apiVersion = KotlinVersion.KOTLIN_2_2
        languageVersion = KotlinVersion.KOTLIN_2_2
    }
}

intellijPlatform {
    // ./gradlew verifyPlugin -PverifyIn=/Applications/GoLand.app,/Applications/PyCharm.app checks the plugin against IDEs installed here.
    pluginVerification {
        ides {
            providers.gradleProperty("verifyIn").orNull?.split(",")?.forEach { local(it) }
        }
    }
    pluginConfiguration {
        ideaVersion {
            sinceBuild = "253"
            untilBuild = provider { null }
        }
    }
}

// ./gradlew runLocalIde -PlocalIde=/Applications/GoLand.app runs the plugin in an IDE installed here.
providers.gradleProperty("localIde").orNull?.let { ide ->
    intellijPlatformTesting.runIde.register("runLocalIde") {
        localPath = file(ide)
    }
}
