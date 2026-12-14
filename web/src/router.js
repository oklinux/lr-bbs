import { createRouter, createWebHistory } from 'vue-router'

import Home from './views/Home.vue'
import Forum from './views/Forum.vue'
import Topic from './views/Topic.vue'
import Blog from './views/Blog.vue'
import Post from './views/Post.vue'
import Wiki from './views/Wiki.vue'
import History from './views/WikiHistory.vue'
import Admin from './views/Admin.vue'
import Activate from './views/Activate.vue'
import Forgot from './views/Forgot.vue'
import Edit from './views/Edit.vue'
import Search from './views/Search.vue'
import Login from './views/Login.vue'
import Me from './views/Me.vue'

const routes = [
  { path: '/', component: Home },
  { path: '/forum', component: Forum },
  { path: '/forum/:slug', component: Forum },
  { path: '/forum/t/:id', component: Topic },
  { path: '/blog', component: Blog },
  { path: '/blog/:slug', component: Post },
  { path: '/wiki', component: Wiki },
  { path: '/wiki/:slug', component: Wiki },
  { path: '/wiki/:slug/history', component: History },
  { path: '/new/:type', component: Edit },
  { path: '/edit/:type/:id', component: Edit },
  { path: '/search', component: Search },
  { path: '/login', component: Login },
  { path: '/activate', component: Activate },
  { path: '/forgot', component: Forgot },
  { path: '/reset', component: Forgot },
  { path: '/me', component: Me },
  { path: '/admin', component: Admin }
]

export default createRouter({ history: createWebHistory(), routes, scrollBehavior: () => ({ top: 0 }) })
