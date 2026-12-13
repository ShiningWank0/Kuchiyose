buildscript {
    repositories {
        mavenCentral()
    }
    dependencies {
        // AGP 9 の組み込みの Kotlin が使う Kotlin Gradle Plugin の版を決める(既定の 2.2.10 より新しい版にする)。
        classpath(libs.kotlin.gradle.plugin)
    }
}

plugins {
    alias(libs.plugins.android.application) apply false
}
