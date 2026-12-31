package com.company.app;

import com.company.demo.Greeter;
import org.apache.commons.lang3.StringUtils;

public final class App {
    private App() {
    }

    public static void main(String[] args) {
        System.out.println(StringUtils.upperCase(Greeter.greet("packhouse")));
    }
}
