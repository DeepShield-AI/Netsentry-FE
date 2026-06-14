import { createRouter, createWebHistory, type RouteRecordRaw } from "vue-router";
import HomeView from "@/views/HomeView.vue";

const routes: RouteRecordRaw[] = [
  { path: "/", name: "home", component: HomeView },
  // M1 阶段补充：dashboard / sessions / alerts / process / settings 等
];

export default createRouter({
  history: createWebHistory(),
  routes,
});
